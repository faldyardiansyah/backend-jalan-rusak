package controllers

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"math/big"
	"net"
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
	otpIOTimeout        = 10 * time.Second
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
	body := fmt.Sprintf("Halo,\r\n\r\nKode OTP untuk %s akun ROADIS Anda adalah: %s\r\n\r\nKode ini berlaku selama 10 menit. Jangan bagikan kode ini kepada siapa pun.\r\n", f.purpose, code)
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

func sendOTPEmail(toEmail, subject, body string) bool {
	host := strings.TrimSpace(os.Getenv("SMTP_HOST"))
	port := strings.TrimSpace(os.Getenv("SMTP_PORT"))
	user := strings.TrimSpace(os.Getenv("SMTP_USER"))
	pass := strings.TrimSpace(os.Getenv("SMTP_PASS"))
	from := strings.TrimSpace(os.Getenv("SMTP_FROM"))
	if from == "" {
		from = user
	}
	if host == "" || port == "" || user == "" || pass == "" || strings.ContainsAny(toEmail+from, "\r\n") {
		return false
	}

	deadline := time.Now().Add(otpIOTimeout)
	conn, err := (&net.Dialer{Deadline: deadline}).Dial("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return false
	}
	defer conn.Close()

	if err := conn.SetDeadline(deadline); err != nil {
		return false
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return false
	}
	if err := client.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
		return false
	}
	if err := client.Auth(smtp.PlainAuth("", user, pass, host)); err != nil {
		return false
	}
	if err := client.Mail(from); err != nil {
		return false
	}
	if err := client.Rcpt(toEmail); err != nil {
		return false
	}
	data, err := client.Data()
	if err != nil {
		return false
	}
	message := fmt.Sprintf("To: %s\r\nFrom: %s\r\nSubject: %s\r\n\r\n%s", toEmail, from, subject, body)
	if _, err := data.Write([]byte(message)); err != nil {
		return false
	}
	return data.Close() == nil
}
