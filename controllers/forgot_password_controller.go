package controllers

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type SendRegisterOTPInput struct {
	Email         string `json:"email" binding:"required,email"`
	CaptchaID     string `json:"captcha_id" binding:"required"`
	CaptchaAnswer string `json:"captcha_answer" binding:"required"`
}

type ForgotPasswordInput struct {
	Email string `json:"email" binding:"required,email"`
}

type ResetPasswordInput struct {
	Email       string `json:"email" binding:"required,email"`
	OTP         string `json:"otp" binding:"required"`
	NewPassword string `json:"new_password" binding:"required,min=6"`
}

func respondOTPError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"status": "error", "message": message, "error": message})
}

func respondOTPVerificationError(c *gin.Context, err error) {
	if errors.Is(err, errOTPLimited) {
		respondOTPError(c, http.StatusTooManyRequests, err.Error())
		return
	}
	respondOTPError(c, http.StatusBadRequest, errInvalidOTP.Error())
}

func requestOTP(c *gin.Context, flow *otpFlow, email string) {
	if !flow.request(config.DB, normalizeOTPEmail(email), otpClientIP(c)) {
		respondOTPError(c, http.StatusTooManyRequests, "Terlalu banyak permintaan OTP. Silakan coba lagi nanti")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Jika alamat email memenuhi syarat, kode OTP akan dikirim.",
	})
}

// SendRegisterOTP memvalidasi CAPTCHA dan meminta pengiriman OTP ke email pendaftar.
func SendRegisterOTP(c *gin.Context) {
	var input SendRegisterOTPInput
	if err := c.ShouldBindJSON(&input); err != nil {
		respondOTPError(c, http.StatusBadRequest, "Lengkapi email dan jawaban verifikasi keamanan")
		return
	}
	if !VerifyCaptcha(input.CaptchaID, input.CaptchaAnswer) {
		respondOTPError(c, http.StatusBadRequest, "Jawaban verifikasi keamanan (CAPTCHA) salah atau sudah kedaluwarsa")
		return
	}
	if config.DB != nil {
		var count int64
		if err := config.DB.WithContext(c.Request.Context()).Model(&models.User{}).
			Where("email = ?", normalizeOTPEmail(input.Email)).
			Count(&count).Error; err == nil && count > 0 {
			respondOTPError(c, http.StatusConflict, "Email sudah terdaftar. Silakan masuk dengan akun Anda.")
			return
		}
	}
	requestOTP(c, registerOTPs, input.Email)
}

// VerifyRegisterOTP reserves a registration OTP until finish is called.
func VerifyRegisterOTP(email, otp, ip string) (finish func(saved bool), err error) {
	_, finish, err = registerOTPs.verify(normalizeOTPEmail(email), strings.TrimSpace(otp), ip)
	return finish, err
}

// RequestPasswordReset meminta pengiriman OTP tanpa mengungkap keberadaan akun.
func RequestPasswordReset(c *gin.Context) {
	var input ForgotPasswordInput
	if err := c.ShouldBindJSON(&input); err != nil {
		respondOTPError(c, http.StatusBadRequest, "Format email tidak valid")
		return
	}
	requestOTP(c, resetOTPs, input.Email)
}

// ResetPassword memverifikasi OTP dan memperbarui kata sandi pengguna.
func ResetPassword(c *gin.Context) {
	var input ResetPasswordInput
	if err := c.ShouldBindJSON(&input); err != nil {
		respondOTPError(c, http.StatusBadRequest, "Lengkapi email, kode OTP, dan kata sandi baru (minimal 6 karakter)")
		return
	}

	email := normalizeOTPEmail(input.Email)
	account, finish, err := resetOTPs.verify(email, strings.TrimSpace(input.OTP), otpClientIP(c))
	if err != nil {
		respondOTPVerificationError(c, err)
		return
	}
	saved := false
	defer func() { finish(saved) }()

	if config.DB == nil {
		respondOTPError(c, http.StatusInternalServerError, "Gagal menyimpan kata sandi baru")
		return
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(input.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		respondOTPError(c, http.StatusInternalServerError, "Gagal memproses kata sandi baru")
		return
	}

	// If a commit succeeded but its acknowledgement was lost, a retry cannot write again.
	result := config.DB.WithContext(c.Request.Context()).Model(&models.User{}).
		Where("id = ? AND email = ? AND token_version = ?", account.id, email, account.tokenVersion).
		Updates(map[string]interface{}{
			"password":            string(hashed),
			"password_changed_at": time.Now(),
			"token_version":       gorm.Expr("token_version + 1"),
		})
	if result.Error != nil || result.RowsAffected != 1 {
		respondOTPError(c, http.StatusInternalServerError, "Gagal menyimpan kata sandi baru")
		return
	}
	saved = true

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Kata sandi berhasil diatur ulang. Silakan masuk kembali.",
	})
}
