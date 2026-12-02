package controllers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"
	"backend-jalan-rusak/services"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type googleTokenVerifier func(context.Context, string, string) (services.GoogleIdentity, error)

var errGoogleWargaRequired = errors.New("Google login requires a warga account")

func GoogleLogin(c *gin.Context) {
	googleLogin(c, config.DB, services.VerifyGoogleIDToken, rand.Reader)
}

func googleLogin(c *gin.Context, db *gorm.DB, verify googleTokenVerifier, random io.Reader) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var input struct {
		IDToken string `json:"id_token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.IDToken) == "" {
		googleLoginError(c, http.StatusBadRequest, "google_token_required", "Token Google wajib disertakan")
		return
	}

	clientID := strings.TrimSpace(os.Getenv("GOOGLE_OAUTH_CLIENT_ID"))
	if clientID == "" {
		googleLoginError(c, http.StatusServiceUnavailable, "google_login_unavailable", "Login Google belum dikonfigurasi")
		return
	}
	if db == nil {
		googleLoginError(c, http.StatusInternalServerError, "google_login_failed", "Koneksi database tidak tersedia")
		return
	}

	ctx := c.Request.Context()
	identity, err := verify(ctx, input.IDToken, clientID)
	if errors.Is(err, services.ErrGoogleEmailNotAuthoritative) {
		googleLoginError(c, http.StatusUnauthorized, "google_email_not_authoritative", "Email akun Google ini belum dapat digunakan untuk login ROADIS")
		return
	}
	if err != nil {
		googleLoginError(c, http.StatusUnauthorized, "google_token_invalid", "Token Google tidak valid atau telah kedaluwarsa")
		return
	}

	var user models.User
	var token string
	// Avoid logging SQL values such as generated password hashes.
	db = db.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard})
	err = db.Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		lookupErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("email = ?", identity.Email).First(&user).Error
		switch {
		case errors.Is(lookupErr, gorm.ErrRecordNotFound):
			created, err := createGoogleUser(tx, identity, now, random)
			if err != nil {
				return err
			}
			user = created
		case lookupErr != nil:
			return lookupErr
		case user.Role != models.RoleWarga:
			return errGoogleWargaRequired
		default:
			updates := map[string]any{"last_login_at": now}
			if user.ProfilePhoto == "" && identity.Picture != "" {
				updates["profile_photo"] = identity.Picture
			}
			if user.TokenVersion == 0 {
				updates["token_version"] = uint(1)
			}
			result := tx.Model(&user).Updates(updates)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errors.New("Google login did not update the account")
			}
			if photo, ok := updates["profile_photo"].(string); ok {
				user.ProfilePhoto = photo
			}
			if user.TokenVersion == 0 {
				user.TokenVersion = 1
			}
		}

		if user.ID == 0 {
			return errors.New("Google login user has no database ID")
		}
		var err error
		token, err = utils.GenerateToken(user.ID, user.Email, user.Role, user.WilayahID, user.TokenVersion)
		return err
	})
	if errors.Is(err, errGoogleWargaRequired) {
		googleLoginError(c, http.StatusForbidden, "google_role_forbidden", "Login Google hanya untuk akun Warga. Gunakan email dan kata sandi.")
		return
	}
	if err != nil {
		googleLoginError(c, http.StatusInternalServerError, "google_login_failed", "Gagal menyelesaikan login Google")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Login Google berhasil",
		"token":   token,
		"user": gin.H{
			"id":           user.ID,
			"nama":         user.Name,
			"email":        user.Email,
			"role":         user.Role,
			"wilayah_id":   user.WilayahID,
			"profil_photo": user.ProfilePhoto,
		},
	})
}

func createGoogleUser(tx *gorm.DB, identity services.GoogleIdentity, now time.Time, random io.Reader) (models.User, error) {
	var secret [32]byte
	if _, err := io.ReadFull(random, secret[:]); err != nil {
		return models.User{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(base64.RawURLEncoding.EncodeToString(secret[:])), bcrypt.DefaultCost)
	if err != nil {
		return models.User{}, err
	}

	user := models.User{
		Name:              identity.Name,
		Email:             identity.Email,
		Role:              models.RoleWarga,
		Password:          string(hash),
		ProfilePhoto:      identity.Picture,
		TokenVersion:      1,
		PasswordChangedAt: &now,
		LastLoginAt:       &now,
	}
	result := tx.Create(&user)
	if result.Error != nil {
		return models.User{}, result.Error
	}
	if result.RowsAffected != 1 {
		return models.User{}, errors.New("Google login did not create an account")
	}
	return user, nil
}

func googleLoginError(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"status": "error", "code": code, "message": message, "error": message})
}
