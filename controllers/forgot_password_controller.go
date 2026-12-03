package controllers

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"net/http"
	"net/smtp"
	"os"
	"strings"
	"sync"
	"time"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

type otpEntry struct {
	code      string
	expiresAt time.Time
}

var (
	resetOTPStore    = make(map[string]otpEntry)
	resetOTPMu       sync.Mutex
	registerOTPStore = make(map[string]otpEntry)
	registerOTPMu    sync.Mutex
)

func generateSixDigitOTP() string {
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return fmt.Sprintf("%06d", time.Now().UnixNano()%900000+100000)
	}
	return fmt.Sprintf("%06d", n.Int64()+100000)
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

	if host == "" || port == "" || user == "" || pass == "" {
		return false
	}

	msg := []byte("To: " + toEmail + "\r\n" +
		"From: " + from + "\r\n" +
		"Subject: " + subject + "\r\n\r\n" +
		body)

	auth := smtp.PlainAuth("", user, pass, host)
	err := smtp.SendMail(host+":"+port, auth, from, []string{toEmail}, msg)
	return err == nil
}

func sendResetOTPEmail(toEmail, code string) bool {
	subject := "Kode Reset Kata Sandi ROADIS"
	body := fmt.Sprintf(
		"Halo,\r\n\r\nKode OTP untuk mengatur ulang kata sandi akun ROADIS Anda adalah: %s\r\n\r\nKode ini berlaku selama 10 menit. Jangan bagikan kode ini kepada siapa pun.\r\n",
		code,
	)
	return sendOTPEmail(toEmail, subject, body)
}

type SendRegisterOTPInput struct {
	Email         string `json:"email" binding:"required,email"`
	CaptchaID     string `json:"captcha_id" binding:"required"`
	CaptchaAnswer string `json:"captcha_answer" binding:"required"`
}

// SendRegisterOTP memvalidasi CAPTCHA dan mengirim OTP 6 digit ke email pendaftar.
func SendRegisterOTP(c *gin.Context) {
	var input SendRegisterOTPInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Lengkapi email dan jawaban verifikasi keamanan",
			"error":   err.Error(),
		})
		return
	}

	if !VerifyCaptcha(input.CaptchaID, input.CaptchaAnswer) {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Jawaban verifikasi keamanan (CAPTCHA) salah atau sudah kedaluwarsa",
			"error":   "Jawaban verifikasi keamanan (CAPTCHA) salah atau sudah kedaluwarsa",
		})
		return
	}

	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
			"error":   "Koneksi database tidak tersedia",
		})
		return
	}

	email := strings.ToLower(strings.TrimSpace(input.Email))
	var count int64
	if err := config.DB.Model(&models.User{}).Where("email = ?", email).Count(&count).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Terjadi kesalahan pada server",
			"error":   "Terjadi kesalahan pada server",
		})
		return
	}
	if count > 0 {
		c.JSON(http.StatusConflict, gin.H{
			"status":  "error",
			"message": "Email sudah terdaftar",
			"error":   "Email sudah terdaftar",
		})
		return
	}

	code := generateSixDigitOTP()
	now := time.Now()

	registerOTPMu.Lock()
	for k, v := range registerOTPStore {
		if now.After(v.expiresAt) {
			delete(registerOTPStore, k)
		}
	}
	registerOTPStore[email] = otpEntry{
		code:      code,
		expiresAt: now.Add(10 * time.Minute),
	}
	registerOTPMu.Unlock()

	subject := "Kode Verifikasi Pendaftaran ROADIS"
	body := fmt.Sprintf(
		"Halo,\r\n\r\nKode OTP verifikasi pendaftaran akun ROADIS Anda adalah: %s\r\n\r\nKode ini berlaku selama 10 menit. Jangan bagikan kode ini kepada siapa pun.\r\n",
		code,
	)
	sent := sendOTPEmail(email, subject, body)
	if !sent {
		fmt.Printf("[ROADIS DEV REGISTER OTP] Email: %s | OTP: %s\n", email, code)
		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"message": "Kode OTP verifikasi berhasil dibuat (mode dev)",
			"dev_otp": code,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Kode OTP verifikasi telah dikirim ke email Anda",
	})
}

// VerifyRegisterOTP memvalidasi OTP pendaftaran dan langsung menghapusnya (one-time use).
func VerifyRegisterOTP(email, otp string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	code := strings.TrimSpace(otp)
	if e == "" || code == "" {
		return false
	}

	registerOTPMu.Lock()
	entry, ok := registerOTPStore[e]
	valid := ok && !time.Now().After(entry.expiresAt) && entry.code == code
	if valid {
		delete(registerOTPStore, e)
	}
	registerOTPMu.Unlock()

	return valid
}

type ForgotPasswordInput struct {
	Email string `json:"email" binding:"required,email"`
}

type ResetPasswordInput struct {
	Email       string `json:"email" binding:"required,email"`
	OTP         string `json:"otp" binding:"required"`
	NewPassword string `json:"new_password" binding:"required,min=6"`
}

// RequestPasswordReset mengirim kode OTP 6 digit untuk reset kata sandi.
func RequestPasswordReset(c *gin.Context) {
	var input ForgotPasswordInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Format email tidak valid",
			"error":   err.Error(),
		})
		return
	}

	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
			"error":   "Koneksi database tidak tersedia",
		})
		return
	}

	email := strings.ToLower(strings.TrimSpace(input.Email))
	var user models.User
	if err := config.DB.Where("email = ?", email).First(&user).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Email tidak terdaftar",
			"error":   "Email tidak terdaftar",
		})
		return
	}

	code := generateSixDigitOTP()
	now := time.Now()

	resetOTPMu.Lock()
	for k, v := range resetOTPStore {
		if now.After(v.expiresAt) {
			delete(resetOTPStore, k)
		}
	}
	resetOTPStore[email] = otpEntry{
		code:      code,
		expiresAt: now.Add(10 * time.Minute),
	}
	resetOTPMu.Unlock()

	sent := sendResetOTPEmail(email, code)
	if !sent {
		fmt.Printf("[ROADIS DEV OTP] Email: %s | OTP: %s\n", email, code)
		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"message": "Kode OTP berhasil dibuat (mode dev)",
			"dev_otp": code,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Kode OTP telah dikirim ke email Anda",
	})
}

// ResetPassword memverifikasi OTP dan memperbarui kata sandi pengguna.
func ResetPassword(c *gin.Context) {
	var input ResetPasswordInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Lengkapi email, kode OTP, dan kata sandi baru (minimal 6 karakter)",
			"error":   err.Error(),
		})
		return
	}

	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
			"error":   "Koneksi database tidak tersedia",
		})
		return
	}

	email := strings.ToLower(strings.TrimSpace(input.Email))
	otp := strings.TrimSpace(input.OTP)

	resetOTPMu.Lock()
	entry, ok := resetOTPStore[email]
	valid := ok && !time.Now().After(entry.expiresAt) && entry.code == otp
	if valid {
		delete(resetOTPStore, email)
	}
	resetOTPMu.Unlock()

	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Kode OTP salah atau sudah kedaluwarsa",
			"error":   "Kode OTP salah atau sudah kedaluwarsa",
		})
		return
	}

	var user models.User
	if err := config.DB.Where("email = ?", email).First(&user).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Akun tidak ditemukan",
			"error":   "Akun tidak ditemukan",
		})
		return
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(input.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal mengenkripsi kata sandi baru",
			"error":   "Gagal mengenkripsi kata sandi baru",
		})
		return
	}

	now := time.Now()
	if err := config.DB.Model(&user).Updates(map[string]interface{}{
		"password":            string(hashed),
		"password_changed_at": &now,
		"token_version":       user.TokenVersion + 1,
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal menyimpan kata sandi baru",
			"error":   "Gagal menyimpan kata sandi baru",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Kata sandi berhasil diatur ulang. Silakan masuk kembali.",
	})
}
