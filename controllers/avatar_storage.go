package controllers

import (
	"mime/multipart"
	"net/http"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func currentAvatar(user models.User) string {
	if user.AvatarURL != nil && *user.AvatarURL != "" {
		return *user.AvatarURL
	}
	return user.ProfilePhoto
}

func replaceAvatar(c *gin.Context, user *models.User, file *multipart.FileHeader) bool {
	scope := utils.MediaScope{Purpose: utils.ProfileAvatar, Owner: user.ID}
	newURL, err := AvatarUploader(c.Request.Context(), file, scope)
	if err != nil {
		avatarStorageError(c, utils.CloudinaryUploadStatus(err), "Gagal mengunggah avatar ke storage")
		return false
	}
	if !updateAvatarColumns(c, *user, &newURL, newURL) {
		var refs int64
		db := config.DB.Session(&gorm.Session{Logger: logger.Discard})
		// A connection failure can leave an uncertain write result. Keep the asset if it may be linked.
		if db.Model(&models.User{}).Where("id = ? AND (avatar_url = ? OR profile_photo = ?)", user.ID, newURL, newURL).
			Count(&refs).Error == nil && refs == 0 {
			_ = AvatarDeleter(newURL, scope)
		}
		return false
	}
	oldURL := currentAvatar(*user)
	user.AvatarURL, user.ProfilePhoto = &newURL, newURL
	if oldURL != "" && oldURL != newURL {
		_ = AvatarDeleter(oldURL, scope)
	}
	return true
}

func updateAvatarColumns(c *gin.Context, user models.User, newURL *string, photo string) bool {
	oldAvatar := ""
	if user.AvatarURL != nil {
		oldAvatar = *user.AvatarURL
	}
	result := config.DB.WithContext(c.Request.Context()).Session(&gorm.Session{Logger: logger.Discard}).
		Model(&user).Where("COALESCE(avatar_url, '') = ? AND COALESCE(profile_photo, '') = ?", oldAvatar, user.ProfilePhoto).
		Updates(map[string]any{"avatar_url": newURL, "profile_photo": photo})
	if result.Error != nil {
		avatarStorageError(c, http.StatusInternalServerError, "Gagal menyimpan perubahan avatar")
		return false
	}
	if result.RowsAffected != 1 {
		avatarStorageError(c, http.StatusConflict, "Avatar sudah berubah. Muat ulang profil dan coba lagi")
		return false
	}
	return true
}

func avatarStorageError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"status": "error", "message": message, "error": message})
}
