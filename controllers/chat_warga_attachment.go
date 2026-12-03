package controllers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var uploadCitizenChatImage = utils.UploadPrivateChatImage
var deleteCitizenChatImage = utils.DeletePrivateChatImage
var readCitizenChatImage = utils.ReadPrivateChatImage

type citizenAttachmentMetadata struct {
	Path      string `json:"path"`
	Name      string `json:"nama"`
	MimeType  string `json:"mime_type"`
	SizeBytes uint   `json:"size_bytes"`
}

func citizenAttachmentFor(image *models.RiwayatChatLampiranWarga) *citizenAttachmentMetadata {
	if image == nil {
		return nil
	}
	return &citizenAttachmentMetadata{
		Path: fmt.Sprintf("/chat/attachments/%d", image.ChatID),
		Name: "Gambar chat", MimeType: image.MimeType, SizeBytes: image.SizeBytes,
	}
}

func loadCitizenChatAttachments(ctx context.Context, chatIDs []uint, chats []models.RiwayatChat) error {
	var images []models.RiwayatChatLampiranWarga
	if err := config.DB.WithContext(ctx).Where("chat_id IN ?", chatIDs).Find(&images).Error; err != nil {
		return err
	}
	byChatID := make(map[uint]*models.RiwayatChatLampiranWarga, len(images))
	for i := range images {
		byChatID[images[i].ChatID] = &images[i]
	}
	for i := range chats {
		chats[i].LampiranWarga = byChatID[chats[i].ID]
	}
	return nil
}

type citizenChatInput struct {
	text     string
	file     *multipart.FileHeader
	mimeType string
}

func chatAttachmentError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"status": "error", "message": message})
}

func readCitizenChatInput(c *gin.Context) (citizenChatInput, bool) {
	var input citizenChatInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxChatAttachmentSizeBytes+64*1024)
	if c.ContentType() == "multipart/form-data" {
		err := c.Request.ParseMultipartForm(MaxChatAttachmentSizeBytes)
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) || errors.Is(err, multipart.ErrMessageTooLarge) {
				chatAttachmentError(c, http.StatusRequestEntityTooLarge, "Ukuran gambar maksimal 5 MB")
			} else {
				chatAttachmentError(c, http.StatusBadRequest, "Format pesan atau lampiran tidak valid")
			}
			return input, false
		}
		form := c.Request.MultipartForm
		input.text = strings.TrimSpace(c.PostForm("pesan"))
		if files := form.File["lampiran"]; len(files) == 1 && len(form.File) == 1 {
			input.file = files[0]
		} else if len(form.File) > 0 {
			chatAttachmentError(c, http.StatusBadRequest, "Maksimal satu gambar per pesan")
			return input, false
		}
	} else {
		var body struct {
			Pesan string `json:"pesan" binding:"required"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			chatAttachmentError(c, http.StatusBadRequest, "Pesan tidak boleh kosong")
			return input, false
		}
		input.text = strings.TrimSpace(body.Pesan)
	}
	if input.text == "" && input.file == nil {
		chatAttachmentError(c, http.StatusBadRequest, "Pesan tidak boleh hanya berisi spasi kosong")
		return input, false
	}
	if len(input.text) > 1000 {
		chatAttachmentError(c, http.StatusBadRequest, "Pesan terlalu panjang (maksimal 1000 karakter)")
		return input, false
	}
	if input.file != nil {
		if input.file.Size > MaxChatAttachmentSizeBytes {
			chatAttachmentError(c, http.StatusRequestEntityTooLarge, "Ukuran gambar maksimal 5 MB")
			return input, false
		}
		input.mimeType = sniffCitizenChatImage(input.file)
		if !allowedMimeTypes[input.mimeType] {
			chatAttachmentError(c, http.StatusUnsupportedMediaType, "Gunakan gambar JPEG, PNG, atau WebP yang valid")
			return input, false
		}
	}
	return input, true
}

func sniffCitizenChatImage(header *multipart.FileHeader) string {
	file, err := header.Open()
	if err != nil {
		return ""
	}
	defer file.Close()
	var prefix [512]byte
	n, err := io.ReadFull(file, prefix[:])
	if n == 0 || (err != nil && !errors.Is(err, io.ErrUnexpectedEOF)) {
		return ""
	}
	return http.DetectContentType(prefix[:n])
}

func persistCitizenChat(c *gin.Context, chat *models.RiwayatChat, input citizenChatInput) bool {
	ctx := c.Request.Context()
	db := config.DB.WithContext(ctx)
	if input.file == nil {
		if err := db.Create(chat).Error; err != nil {
			chatAttachmentError(c, http.StatusInternalServerError, "Gagal mengirim pesan")
			return false
		}
		return true
	}

	asset, err := uploadCitizenChatImage(ctx, input.file, chat.LaporanKerusakanID, input.mimeType)
	if err != nil {
		chatAttachmentError(c, utils.CloudinaryUploadStatus(err), "Gagal mengunggah gambar chat")
		return false
	}
	image := models.RiwayatChatLampiranWarga{
		PublicID: asset.PublicID, Format: asset.Format, MimeType: input.mimeType, SizeBytes: uint(input.file.Size),
	}
	// Keep provider identifiers out of SQL errors and slow-query logs.
	err = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(chat).Error; err != nil {
			return err
		}
		image.ChatID = chat.ID
		return tx.Create(&image).Error
	})
	if err != nil {
		cleanupUnlinkedCitizenChatImage(image.PublicID, chat.LaporanKerusakanID)
		chatAttachmentError(c, http.StatusInternalServerError, "Gagal menyimpan pesan dan gambar")
		return false
	}
	return true
}

func cleanupUnlinkedCitizenChatImage(publicID string, reportID uint) {
	// A commit failure can be ambiguous. Delete this upload only when the database
	// confirms the exact object was never linked. Do not use the canceled request context.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db := config.DB.WithContext(ctx).Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	var count int64
	if err := db.Model(&models.RiwayatChatLampiranWarga{}).Where("public_id = ?", publicID).Count(&count).Error; err != nil {
		log.Print("Penyimpanan chat gagal; status lampiran privat belum dapat diverifikasi")
		return
	}
	if count == 0 && deleteCitizenChatImage(ctx, publicID, reportID) != nil {
		log.Print("Lampiran privat chat yang belum tersimpan gagal dibersihkan")
	}
}

func GetLampiranChatWarga(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	role, userID, ok := getAuthContext(c)
	if !ok {
		return
	}
	chatID, err := strconv.ParseUint(c.Param("chat_id"), 10, 64)
	if err != nil || chatID == 0 {
		chatAttachmentError(c, http.StatusBadRequest, "ID pesan tidak valid")
		return
	}
	if config.DB == nil {
		chatAttachmentError(c, http.StatusServiceUnavailable, "Koneksi database tidak tersedia")
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var chat models.RiwayatChat
	var report models.LaporanKerusakan
	if err := db.First(&chat, chatID).Error; err != nil {
		citizenAttachmentLookupError(c, err)
		return
	}
	if err := db.First(&report, chat.LaporanKerusakanID).Error; err != nil {
		citizenAttachmentLookupError(c, err)
		return
	}
	if !utils.CekAksesLaporan(role, userID, report) || (role == string(models.RoleWarga) && chat.UserID != userID) {
		chatAttachmentError(c, http.StatusForbidden, "Anda tidak memiliki akses ke lampiran ini")
		return
	}
	var image models.RiwayatChatLampiranWarga
	if err := db.First(&image, "chat_id = ?", chat.ID).Error; err != nil {
		citizenAttachmentLookupError(c, err)
		return
	}
	content, err := readCitizenChatImage(c.Request.Context(), image.PublicID, image.Format, image.MimeType, report.ID)
	if err != nil {
		citizenAttachmentDeliveryError(c, chat.ID, err)
		return
	}
	c.Data(http.StatusOK, image.MimeType, content)
}

func citizenAttachmentDeliveryError(c *gin.Context, chatID uint, err error) {
	if c.Request.Context().Err() != nil {
		return
	}
	var upstream utils.PrivateChatUpstreamStatus
	switch {
	case errors.As(err, &upstream):
		if int(upstream) == http.StatusNotFound {
			chatAttachmentError(c, http.StatusNotFound, "Lampiran chat tidak ditemukan")
			return
		}
		log.Printf("Cloudinary menolak pengambilan lampiran chat_id=%d upstream_status=%d", chatID, upstream)
		if int(upstream) == http.StatusGatewayTimeout {
			chatAttachmentError(c, http.StatusGatewayTimeout, "Waktu mengambil gambar chat habis. Coba lagi.")
			return
		}
	case errors.Is(err, context.DeadlineExceeded):
		log.Printf("Pengambilan lampiran chat_id=%d dari Cloudinary timeout", chatID)
		chatAttachmentError(c, http.StatusGatewayTimeout, "Waktu mengambil gambar chat habis. Coba lagi.")
		return
	default:
		log.Printf("Pengambilan lampiran chat_id=%d gagal saat menyiapkan, menghubungi, atau memvalidasi respons Cloudinary", chatID)
	}
	chatAttachmentError(c, http.StatusBadGateway, "Gambar chat belum dapat dimuat")
}

func citizenAttachmentLookupError(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		chatAttachmentError(c, http.StatusNotFound, "Lampiran chat tidak ditemukan")
	} else {
		chatAttachmentError(c, http.StatusInternalServerError, "Gagal mengambil lampiran chat")
	}
}
