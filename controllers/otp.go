package controllers

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/smtp"
	"os"
	"strings"
	"sync"
	"time"

	"backend-jalan-rusak/models"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	otpLifetime         = 10 * time.Minute
	otpRateWindow       = 10 * time.Minute
	otpSendsPerEmail    = 3
	otpSendsPerIP       = 10
	otpFailuresPerEmail = 5
	otpAttemptsPerIP    = 30
	otpBucketCapacity   = 10000
	otpDeliveryCapacity = 16
	otpIOTimeout        = 15 * time.Second
)

var (
	registerOTPs = newOTPFlow("Kode Verifikasi Pendaftaran ROADIS", "memverifikasi pendaftaran", false)
	resetOTPs    = newOTPFlow("Kode Reset Kata Sandi ROADIS", "mengatur ulang kata sandi", true)

	errInvalidOTP = errors.New("Kode OTP salah, kedaluwarsa, atau sudah digunakan")
	errOTPLimited = errors.New("Terlalu banyak percobaan OTP. Silakan coba lagi nanti")
)

type otpPhase uint8

const (
	otpIdle otpPhase = iota
	otpDelivering
	otpVerifying
)

type otpEntry struct {
	code      string
	account   otpAccount
	expiresAt time.Time
	failures  int
	phase     otpPhase
}

type otpAccount struct {
	id           uint
	tokenVersion uint
}

type otpCounter struct {
	count   int
	resetAt time.Time
}

type otpFlow struct {
	mu             sync.Mutex
	entries        map[string]otpEntry
	sendsByIP      map[string]otpCounter
	sendsByEmail   map[string]otpCounter
	attemptsByIP   map[string]otpCounter
	failuresByMail map[string]otpCounter
	nextCleanup    time.Time
	deliveries     chan struct{}
	subject        string
	purpose        string
	requiresUser   bool
	sendEmail      func(string, string, string) bool
}

func newOTPFlow(subject, purpose string, requiresUser bool) *otpFlow {
	return &otpFlow{
		entries:        make(map[string]otpEntry),
		sendsByIP:      make(map[string]otpCounter),
		sendsByEmail:   make(map[string]otpCounter),
		attemptsByIP:   make(map[string]otpCounter),
		failuresByMail: make(map[string]otpCounter),
		deliveries:     make(chan struct{}, otpDeliveryCapacity),
		subject:        subject,
		purpose:        purpose,
		requiresUser:   requiresUser,
		sendEmail:      sendOTPEmail,
	}
}

func normalizeOTPEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func otpClientIP(c *gin.Context) string {
	// Use the socket peer. Forwarding headers are untrusted without a proxy allowlist.
	remoteIP := c.RemoteIP()
	if ip, err := netip.ParseAddr(remoteIP); err == nil {
		ip = ip.Unmap()
		if ip.Is6() {
			return netip.PrefixFrom(ip.WithZone(""), 64).Masked().String()
		}
		return ip.String()
	}
	return remoteIP
}

func otpLimitReached(buckets map[string]otpCounter, key string, limit int, now time.Time) bool {
	bucket, exists := buckets[key]
	if !exists {
		return len(buckets) >= otpBucketCapacity
	}
	return now.Before(bucket.resetAt) && bucket.count >= limit
}

func countOTPRequest(buckets map[string]otpCounter, key string, now time.Time) {
	bucket := buckets[key]
	if !now.Before(bucket.resetAt) {
		bucket = otpCounter{resetAt: now.Add(otpRateWindow)}
	}
	bucket.count++
	buckets[key] = bucket
}

// cleanup must run under f.mu.
func (f *otpFlow) cleanup(now time.Time) {
	if now.Before(f.nextCleanup) {
		return
	}
	f.nextCleanup = now.Add(time.Minute)
	for key, entry := range f.entries {
		if entry.phase == otpIdle && !now.Before(entry.expiresAt) {
			delete(f.entries, key)
		}
	}
	for _, buckets := range []map[string]otpCounter{f.sendsByIP, f.sendsByEmail, f.attemptsByIP, f.failuresByMail} {
		for key, bucket := range buckets {
			if !now.Before(bucket.resetAt) {
				delete(buckets, key)
			}
		}
	}
}

// request returns false only when the caller exceeds a request limit.
// Account lookup and delivery run after admission, independent of the HTTP response.
func (f *otpFlow) request(db *gorm.DB, email, ip string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	now := time.Now()
	f.cleanup(now)
	if otpLimitReached(f.sendsByIP, ip, otpSendsPerIP, now) {
		return false
	}
	countOTPRequest(f.sendsByIP, ip, now)
	if otpLimitReached(f.sendsByEmail, email, otpSendsPerEmail, now) {
		return false
	}
	countOTPRequest(f.sendsByEmail, email, now)

	entry := f.entries[email]
	if entry.phase != otpIdle {
		return true
	}
	select {
	case f.deliveries <- struct{}{}:
		entry.phase = otpDelivering
		f.entries[email] = entry
		go f.deliver(db, email, entry)
	default:
	}
	return true
}

func (f *otpFlow) deliver(db *gorm.DB, email string, entry otpEntry) {
	defer func() {
		f.mu.Lock()
		entry.phase = otpIdle
		if time.Now().Before(entry.expiresAt) {
			f.entries[email] = entry
		} else {
			delete(f.entries, email)
		}
		f.mu.Unlock()
		<-f.deliveries
	}()

	if db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), otpIOTimeout)
	defer cancel()

	var user models.User
	recipient := email
	err := db.WithContext(ctx).Select("id", "email", "token_version").Where("email = ?", email).Take(&user).Error
	if f.requiresUser {
		// The database collation can match addresses that differ beyond letter case.
		if err != nil || normalizeOTPEmail(user.Email) != email {
			return
		}
		recipient = user.Email
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return
	}

	code, err := generateSixDigitOTP(entry.code)
	if err != nil {
		return
	}
	body := buildOTPEmailHTML(f.purpose, code)
	if f.sendEmail(recipient, f.subject, body) {
		entry = otpEntry{
			code:      code,
			account:   otpAccount{id: user.ID, tokenVersion: user.TokenVersion},
			expiresAt: time.Now().Add(otpLifetime),
		}
	}
}

// verify reserves a valid code for one caller. finish releases the reservation
// and consumes the code only after the caller persists the change.
func (f *otpFlow) verify(email, code, ip string) (otpAccount, func(bool), error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	now := time.Now()
	f.cleanup(now)
	if otpLimitReached(f.attemptsByIP, ip, otpAttemptsPerIP, now) {
		return otpAccount{}, nil, errOTPLimited
	}
	countOTPRequest(f.attemptsByIP, ip, now)
	if otpLimitReached(f.failuresByMail, email, otpFailuresPerEmail, now) {
		return otpAccount{}, nil, errOTPLimited
	}

	entry := f.entries[email]
	if entry.phase == otpVerifying {
		return otpAccount{}, nil, errInvalidOTP
	}
	if entry.phase == otpDelivering || !now.Before(entry.expiresAt) || entry.failures >= otpFailuresPerEmail || subtle.ConstantTimeCompare([]byte(entry.code), []byte(code)) != 1 {
		countOTPRequest(f.failuresByMail, email, now)
		if entry.phase == otpIdle && now.Before(entry.expiresAt) && entry.failures < otpFailuresPerEmail {
			entry.failures++
			f.entries[email] = entry
		}
		return otpAccount{}, nil, errInvalidOTP
	}

	entry.phase = otpVerifying
	f.entries[email] = entry
	return entry.account, func(saved bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if saved || !time.Now().Before(entry.expiresAt) {
			delete(f.entries, email)
			return
		}
		entry.phase = otpIdle
		f.entries[email] = entry
	}, nil
}

func generateSixDigitOTP(previous string) (string, error) {
	for {
		n, err := rand.Int(rand.Reader, big.NewInt(900000))
		if err != nil {
			return "", err
		}
		code := fmt.Sprintf("%06d", n.Int64()+100000)
		if code != previous {
			return code, nil
		}
	}
}

func buildOTPEmailHTML(purpose, code string) string {
	safePurpose := html.EscapeString(purpose)
	safeCode := html.EscapeString(code)
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="id">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>Kode OTP ROADIS</title>
</head>
<body style="margin:0;padding:0;background-color:#F1F5F9;font-family:'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#1E293B;">
  <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="background-color:#F1F5F9;padding:32px 16px;">
    <tr>
      <td align="center">
        <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="max-width:520px;background-color:#FFFFFF;border-radius:16px;overflow:hidden;border:1px solid #E2E8F0;">
          <tr>
            <td style="background:linear-gradient(135deg,#0B2545 0%%,#13407A 100%%);padding:28px 32px;text-align:center;">
              <div style="display:inline-block;background-color:rgba(255,255,255,0.14);border:1px solid rgba(255,255,255,0.28);border-radius:999px;padding:6px 14px;font-size:12px;font-weight:700;letter-spacing:1.4px;color:#FFFFFF;text-transform:uppercase;">
                ROADIS • Kabupaten Indramayu
              </div>
              <h1 style="margin:14px 0 6px;font-size:22px;line-height:1.3;font-weight:700;color:#FFFFFF;">
                Verifikasi Keamanan Akun
              </h1>
              <p style="margin:0;font-size:13px;line-height:1.5;color:#CBD5E1;">
                Sistem Pelaporan &amp; Pemantauan Infrastruktur Jalan
              </p>
            </td>
          </tr>
          <tr>
            <td style="padding:32px;">
              <p style="margin:0 0 12px;font-size:15px;line-height:1.6;color:#33415A;">
                Halo,
              </p>
              <p style="margin:0 0 24px;font-size:15px;line-height:1.6;color:#33415A;">
                Gunakan kode verifikasi (OTP) berikut untuk <strong>%s</strong> akun ROADIS Anda:
              </p>
              <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="margin:0 0 24px;">
                <tr>
                  <td align="center" style="background-color:#EFF6FF;border:1.5px dashed #93C5FD;border-radius:12px;padding:20px 16px;">
                    <div style="font-size:11px;font-weight:700;letter-spacing:1.2px;text-transform:uppercase;color:#1D4ED8;margin-bottom:8px;">
                      Kode OTP Anda
                    </div>
                    <div style="font-family:'Courier New',Courier,monospace;font-size:34px;font-weight:800;letter-spacing:8px;color:#0B2545;line-height:1.2;">
                      %s
                    </div>
                  </td>
                </tr>
              </table>
              <table role="presentation" width="100%%" cellspacing="0" cellpadding="0" style="background-color:#FEF3C7;border-radius:10px;padding:12px 16px;margin-bottom:24px;">
                <tr>
                  <td style="font-size:13px;line-height:1.5;color:#92400E;">
                    <strong>Penting:</strong> Kode ini berlaku selama <strong>10 menit</strong>. Demi keamanan, jangan pernah membagikan kode ini kepada siapa pun.
                  </td>
                </tr>
              </table>
              <p style="margin:0;font-size:13px;line-height:1.6;color:#64748B;">
                Jika Anda tidak merasa melakukan permintaan ini, abaikan saja email ini.
              </p>
            </td>
          </tr>
          <tr>
            <td style="background-color:#F8FAFC;border-top:1px solid #E2E8F0;padding:18px 32px;text-align:center;">
              <p style="margin:0;font-size:12px;color:#94A3B8;">
                Email otomatis dari <strong>ROADIS</strong> • Jangan balas email ini
              </p>
            </td>
          </tr>
        </table>
      </td>
    </tr>
  </table>
</body>
</html>`, safePurpose, safeCode)
}

func sendOTPEmail(toEmail, subject, body string) bool {
	host := strings.TrimSpace(os.Getenv("SMTP_HOST"))
	port := strings.TrimSpace(os.Getenv("SMTP_PORT"))
	user := strings.TrimSpace(os.Getenv("SMTP_USER"))
	pass := strings.TrimSpace(os.Getenv("SMTP_PASS"))
	from := strings.TrimSpace(os.Getenv("SMTP_FROM"))
	if from == "" {
		from = user
	}
	if strings.ContainsAny(toEmail+from, "\r\n") {
		return false
	}

	fromHeader := from
	if fromHeader != "" && !strings.Contains(fromHeader, "<") {
		fromHeader = fmt.Sprintf("ROADIS <%s>", from)
	}

	// Gunakan Resend HTTPS API jika SMTP_HOST adalah smtp.resend.com (lebih cepat & bebas delay/blokir port 587)
	if strings.EqualFold(host, "smtp.resend.com") && pass != "" && fromHeader != "" {
		return sendViaResendAPI(toEmail, fromHeader, subject, body, pass)
	}

	if host == "" || port == "" || user == "" || pass == "" {
		return false
	}

	deadline := time.Now().Add(otpIOTimeout)
	conn, err := (&net.Dialer{Deadline: deadline}).Dial("tcp", net.JoinHostPort(host, port))
	if err != nil {
		log.Printf("[ROADIS OTP] SMTP dial gagal (%s:%s): %v", host, port, err)
		return false
	}
	defer conn.Close()

	if err := conn.SetDeadline(deadline); err != nil {
		return false
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		log.Printf("[ROADIS OTP] SMTP client gagal: %v", err)
		return false
	}
	if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
		log.Printf("[ROADIS OTP] SMTP StartTLS gagal: %v", err)
		return false
	}
	if err := client.Auth(smtp.PlainAuth("", user, pass, host)); err != nil {
		log.Printf("[ROADIS OTP] SMTP auth gagal: %v", err)
		return false
	}
	if err := client.Mail(from); err != nil {
		log.Printf("[ROADIS OTP] SMTP Mail gagal: %v", err)
		return false
	}
	if err := client.Rcpt(toEmail); err != nil {
		log.Printf("[ROADIS OTP] SMTP Rcpt gagal: %v", err)
		return false
	}
	data, err := client.Data()
	if err != nil {
		log.Printf("[ROADIS OTP] SMTP Data gagal: %v", err)
		return false
	}
	message := fmt.Sprintf("To: %s\r\nFrom: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=\"UTF-8\"\r\n\r\n%s", toEmail, fromHeader, subject, body)
	if _, err := data.Write([]byte(message)); err != nil {
		log.Printf("[ROADIS OTP] SMTP write gagal: %v", err)
		return false
	}
	if err := data.Close(); err != nil {
		log.Printf("[ROADIS OTP] SMTP close gagal: %v", err)
		return false
	}
	return true
}

func sendViaResendAPI(toEmail, fromHeader, subject, htmlBody, apiKey string) bool {
	payload, err := json.Marshal(map[string]any{
		"from":    fromHeader,
		"to":      []string{toEmail},
		"subject": subject,
		"html":    htmlBody,
	})
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), otpIOTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.resend.com/emails", bytes.NewReader(payload))
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := (&http.Client{Timeout: otpIOTimeout}).Do(req)
	if err != nil {
		log.Printf("[ROADIS OTP] Resend API error: %v", err)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		log.Printf("[ROADIS OTP] Resend API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		return false
	}
	return true
}
