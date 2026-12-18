package controllers

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

var (
	// AvatarUploader dan AvatarDeleter menggunakan fungsi Cloudinary existing
	// Bisa di-override pada unit test
	AvatarUploader = utils.UploadCloudinary
	AvatarDeleter  = utils.DeleteCloudinary
)

// Regex validasi nomor telepon Indonesia:
// Menerima awalan 0, +62, atau 62 diikuti 8-14 digit, dapat mengandung spasi atau tanda hubung (-)
var indonesianPhoneRegex = regexp.MustCompile(`^(\+62|62|0)[0-9\- ]{8,20}$`)

func IsValidIndonesianPhone(phone string) bool {
	trimmed := strings.TrimSpace(phone)
	if len(trimmed) > 25 {
		return false
	}
	if !indonesianPhoneRegex.MatchString(trimmed) {
		return false
	}
	// Hitung hanya digit numerik
	digitsOnly := regexp.MustCompile(`[0-9]`).FindAllString(trimmed, -1)
	totalDigits := len(digitsOnly)
	return totalDigits >= 9 && totalDigits <= 16
}

// GET /api/profile
func GetProfile(c *gin.Context) {
	userID, ok := getUserIDFromContext(c)
	if !ok {
		return
	}

	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
		})
		return
	}

	var user models.User
	if err := config.DB.Preload("Wilayah").Where("deleted_at IS NULL").First(&user, userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Pengguna tidak ditemukan",
		})
		return
	}

	avatarURL := user.AvatarURL
	if avatarURL == nil && user.ProfilePhoto != "" {
		avatarURL = &user.ProfilePhoto
	}

	var wilayahData *models.Wilayah
	if user.WilayahID != nil && user.Wilayah.ID != 0 {
		wilayahData = &user.Wilayah
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Profil berhasil diambil",
		"data": gin.H{
			"id":                  user.ID,
			"name":                user.Name,
			"email":               user.Email,
			"phone":               user.Phone,
			"role":                user.Role,
			"wilayah_id":          user.WilayahID,
			"wilayah":             wilayahData,
			"avatar_url":          avatarURL,
			"last_login_at":       user.LastLoginAt,
			"password_changed_at": user.PasswordChangedAt,
		},
	})
}

type UpdateProfileInput struct {
	Name  *string `json:"name"`
	Phone *string `json:"phone"`
}

// PUT /api/profile
func UpdateProfile(c *gin.Context) {
	userID, ok := getUserIDFromContext(c)
	if !ok {
		return
	}

	var input UpdateProfileInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Format request tidak valid: " + err.Error(),
		})
		return
	}

	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
		})
		return
	}

	var user models.User
	if err := config.DB.Preload("Wilayah").Where("deleted_at IS NULL").First(&user, userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Pengguna tidak ditemukan",
		})
		return
	}

	// Validasi Name
	if input.Name == nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Nama wajib diisi",
		})
		return
	}

	trimmedName := strings.TrimSpace(*input.Name)
	if trimmedName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Nama tidak boleh kosong atau hanya berisi spasi",
		})
		return
	}
	if len([]rune(trimmedName)) > 150 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Nama maksimal 150 karakter",
		})
		return
	}
	user.Name = trimmedName

	// Validasi Phone (opsional)
	if input.Phone != nil {
		trimmedPhone := strings.TrimSpace(*input.Phone)
		if trimmedPhone == "" {
			user.Phone = nil
		} else {
			if !IsValidIndonesianPhone(trimmedPhone) {
				c.JSON(http.StatusBadRequest, gin.H{
					"status":  "error",
					"message": "Format nomor telepon tidak valid. Gunakan format nomor telepon Indonesia yang umum (contoh: 08123456789 atau +628123456789)",
				})
				return
			}
			user.Phone = &trimmedPhone
		}
	}

	if err := config.DB.Save(&user).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal memperbarui profil",
		})
		return
	}

	avatarURL := user.AvatarURL
	if avatarURL == nil && user.ProfilePhoto != "" {
		avatarURL = &user.ProfilePhoto
	}

	var wilayahData *models.Wilayah
	if user.WilayahID != nil && user.Wilayah.ID != 0 {
		wilayahData = &user.Wilayah
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Profil berhasil diperbarui",
		"data": gin.H{
			"id":                  user.ID,
			"name":                user.Name,
			"email":               user.Email,
			"phone":               user.Phone,
			"role":                user.Role,
			"wilayah_id":          user.WilayahID,
			"wilayah":             wilayahData,
			"avatar_url":          avatarURL,
			"last_login_at":       user.LastLoginAt,
			"password_changed_at": user.PasswordChangedAt,
		},
	})
}

type ChangePasswordInput struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// PUT /api/profile/password
func ChangePassword(c *gin.Context) {
	userID, ok := getUserIDFromContext(c)
	if !ok {
		return
	}

	var input ChangePasswordInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Format request tidak valid: " + err.Error(),
		})
		return
	}

	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
		})
		return
	}

	if strings.TrimSpace(input.CurrentPassword) == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Password saat ini wajib diisi",
		})
		return
	}

	trimmedNewPassword := strings.TrimSpace(input.NewPassword)
	if trimmedNewPassword == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Password baru tidak boleh kosong atau hanya berisi spasi",
		})
		return
	}

	if len(input.NewPassword) < 6 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Password baru minimal 6 karakter",
		})
		return
	}

	var user models.User
	if err := config.DB.Where("deleted_at IS NULL").First(&user, userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Pengguna tidak ditemukan",
		})
		return
	}

	// Verifikasi current password
	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(input.CurrentPassword)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Password saat ini salah",
		})
		return
	}

	// Enkripsi new password
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(input.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal mengenkripsi password",
		})
		return
	}

	now := time.Now()
	user.Password = string(hashedPassword)
	user.PasswordChangedAt = &now
	if user.TokenVersion == 0 {
		user.TokenVersion = 1
	}
	user.TokenVersion++

	if err := config.DB.Save(&user).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal memperbarui password",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Password berhasil diperbarui",
	})
}

// PUT /api/profile/avatar
func UploadAvatar(c *gin.Context) {
	userID, ok := getUserIDFromContext(c)
	if !ok {
		return
	}

	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
		})
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*1024*1024+128*1024)
	fileHeader, err := c.FormFile("avatar")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "File avatar wajib diunggah (field: avatar)",
		})
		return
	}

	// Validasi file terpusat via utils.ValidateImageFile (maksimal 2 MB, JPG/PNG/WEBP, byte sniffing)
	if errVal := utils.ValidateImageFile(fileHeader, 2*1024*1024); errVal != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": errVal.Error(),
		})
		return
	}

	var user models.User
	if err := config.DB.Where("deleted_at IS NULL").First(&user, userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Pengguna tidak ditemukan",
		})
		return
	}

	if !replaceAvatar(c, &user, fileHeader) {
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Avatar berhasil diperbarui",
		"data": gin.H{
			"avatar_url": user.AvatarURL,
		},
	})
}

// DELETE /api/profile/avatar
func DeleteAvatar(c *gin.Context) {
	userID, ok := getUserIDFromContext(c)
	if !ok {
		return
	}

	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
		})
		return
	}

	var user models.User
	if err := config.DB.Where("deleted_at IS NULL").First(&user, userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Pengguna tidak ditemukan",
		})
		return
	}

	oldAvatar := currentAvatar(user)
	if oldAvatar != "" {
		if !updateAvatarColumns(c, user, nil, "") {
			return
		}
		_ = AvatarDeleter(oldAvatar, utils.MediaScope{Purpose: utils.ProfileAvatar, Owner: user.ID})
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Avatar berhasil dihapus",
	})
}

// DELETE /api/profile
func DeleteAccount(c *gin.Context) {
	userID, ok := getUserIDFromContext(c)
	if !ok {
		return
	}
	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
		})
		return
	}

	var user models.User
	if err := config.DB.WithContext(c.Request.Context()).
		Where("id = ? AND deleted_at IS NULL", userID).
		First(&user).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Akun tidak ditemukan",
		})
		return
	}

	if user.Role != models.RoleWarga {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  "error",
			"message": "Akun administrator tidak dapat dihapus melalui menu ini",
		})
		return
	}

	oldAvatar := currentAvatar(user)
	// Bebaskan email agar bisa dipakai daftar ulang tanpa melanggar foreign key laporan/chat lama
	anonymizedEmail := "deleted_" + time.Now().Format("20060102150405") + "_" + user.Email
	if len(anonymizedEmail) > 180 {
		anonymizedEmail = anonymizedEmail[:180]
	}
	if err := config.DB.WithContext(c.Request.Context()).Model(&user).Update("email", anonymizedEmail).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal menghapus akun",
		})
		return
	}
	if err := config.DB.WithContext(c.Request.Context()).Delete(&user).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal menghapus akun",
		})
		return
	}

	if oldAvatar != "" {
		_ = AvatarDeleter(oldAvatar, utils.MediaScope{Purpose: utils.ProfileAvatar, Owner: user.ID})
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Akun berhasil dihapus secara permanen",
	})
}
