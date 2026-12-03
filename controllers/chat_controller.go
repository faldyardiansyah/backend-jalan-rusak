package controllers

import (
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
)

const (
	MaxChatAttachmentSizeBytes = 5 * 1024 * 1024 // 5 MB
)

var chatAttachmentUploader = utils.UploadCloudinary
var chatAttachmentDeleter = utils.DeleteCloudinary

var allowedMimeTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

type LampiranBalasan struct {
	URL      string `json:"url"`
	Nama     string `json:"nama"`
	MimeType string `json:"mime_type"`
}

type ChatResponse struct {
	ID                   uint             `json:"id"`
	LaporanKerusakanID   uint             `json:"laporan_kerusakan_id"`
	UserID               uint             `json:"user_id"`
	User                 models.User      `json:"user"`
	Pesan                string           `json:"pesan"`
	WaktuKirim           string           `json:"waktu_kirim"`
	AdminID              *uint            `json:"admin_id"`
	Admin                *models.User     `json:"admin,omitempty"`
	Balasan              *string          `json:"balasan"`
	WaktuBalas           string           `json:"waktu_balas"`
	LampiranBalasan      *LampiranBalasan `json:"lampiran_balasan,omitempty"`
	LampiranBalasanURL   *string          `json:"lampiran_balasan_url,omitempty"`
	MenungguBalasanAdmin bool             `json:"menunggu_balasan_admin"`
}

type AdminInboxItem struct {
	LaporanID                  uint   `json:"laporan_id"`
	JudulLaporan               string `json:"judul_laporan"`
	JenisJalan                 string `json:"jenis_jalan"`
	StatusLaporan              string `json:"status_laporan"`
	WilayahID                  uint   `json:"wilayah_id"`
	NamaWilayah                string `json:"nama_wilayah"`
	UserID                     uint   `json:"user_id"`
	NamaWarga                  string `json:"nama_warga"`
	ProfilePhoto               string `json:"profile_photo"`
	IsiPesanTerakhir           string `json:"isi_pesan_terakhir"`
	WaktuPesanTerakhir         string `json:"waktu_pesan_terakhir"`
	MenungguBalasanAdmin       bool   `json:"menunggu_balasan_admin"`
	JumlahPesanMenungguBalasan int    `json:"jumlah_pesan_menunggu_balasan"`
	TotalPesan                 int    `json:"total_pesan"`
}

func FormatChatToResponse(chat models.RiwayatChat) ChatResponse {
	waktuBalas := ""

	if chat.DibalasAt != nil {
		waktuBalas = utils.FormatTanggalIndo(chat.DibalasAt)
	}

	var lampiran *LampiranBalasan
	if chat.LampiranBalasanURL != nil && *chat.LampiranBalasanURL != "" {
		nama := ""
		if chat.LampiranBalasanNama != nil {
			nama = *chat.LampiranBalasanNama
		}
		mime := ""
		if chat.LampiranBalasanMimeType != nil {
			mime = *chat.LampiranBalasanMimeType
		}
		lampiran = &LampiranBalasan{
			URL:      *chat.LampiranBalasanURL,
			Nama:     nama,
			MimeType: mime,
		}
	}

	return ChatResponse{
		ID:                   chat.ID,
		LaporanKerusakanID:   chat.LaporanKerusakanID,
		UserID:               chat.UserID,
		User:                 chat.User,
		Pesan:                chat.Pesan,
		WaktuKirim:           utils.FormatTanggalIndo(&chat.CreatedAt),
		AdminID:              chat.AdminID,
		Admin:                chat.Admin,
		Balasan:              chat.Balasan,
		WaktuBalas:           waktuBalas,
		LampiranBalasan:      lampiran,
		LampiranBalasanURL:   chat.LampiranBalasanURL,
		MenungguBalasanAdmin: (chat.Balasan == nil || *chat.Balasan == "") && lampiran == nil,
	}
}

func getAuthContext(c *gin.Context) (string, uint, bool) {
	roleVal, existsRole := c.Get("role")
	userIDVal, existsUserID := c.Get("user_id")

	if !existsRole || !existsUserID {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"message": "User tidak terautentikasi",
		})
		return "", 0, false
	}

	role, ok := roleVal.(string)
	if !ok || role == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Role tidak valid",
		})
		return "", 0, false
	}

	if role != string(models.RoleWarga) &&
		role != string(models.RoleAdminPemdes) &&
		role != string(models.RoleAdminPu) &&
		role != string(models.RoleSuperAdmin) {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  "error",
			"message": "Role tidak dikenal atau tidak memiliki hak akses",
		})
		return "", 0, false
	}

	var userID uint
	switch v := userIDVal.(type) {
	case uint:
		userID = v
	case float64:
		userID = uint(v)
	case int:
		userID = uint(v)
	default:
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "User ID tidak valid",
		})
		return "", 0, false
	}

	if userID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"message": "User ID tidak valid",
		})
		return "", 0, false
	}

	return role, userID, true
}

func GetChatByLaporanID(c *gin.Context) {
	laporanIDStr := c.Param("id")
	laporanID, errID := strconv.ParseUint(laporanIDStr, 10, 32)
	if errID != nil || laporanID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "ID laporan tidak valid",
		})
		return
	}

	roleStr, userID, ok := getAuthContext(c)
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

	var laporan models.LaporanKerusakan
	if err := config.DB.Where("id = ? AND deleted_at IS NULL", laporanID).First(&laporan).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Laporan tidak ditemukan",
		})
		return
	}

	if !utils.CekAksesLaporan(roleStr, userID, laporan) {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  "error",
			"message": "Anda tidak memiliki akses ke laporan ini",
		})
		return
	}

	var listChat []models.RiwayatChat
	if err := config.DB.Preload("User").Preload("Admin").
		Where("laporan_kerusakan_id = ? AND deleted_at IS NULL", laporan.ID).
		Order("created_at ASC").
		Find(&listChat).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal mengambil riwayat chat",
		})
		return
	}

	var replies []models.RiwayatChatBalasan
	if len(listChat) > 0 {
		chatIDs := make([]uint, 0, len(listChat))
		for _, chat := range listChat {
			chatIDs = append(chatIDs, chat.ID)
		}
		if err := config.DB.WithContext(c.Request.Context()).Preload("Sender").
			Where("chat_id IN ?", chatIDs).Find(&replies).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"status": "error", "message": "Gagal mengambil balasan chat"})
			return
		}
		if err := loadCitizenChatAttachments(c.Request.Context(), chatIDs, listChat); err != nil {
			chatAttachmentError(c, http.StatusInternalServerError, "Gagal mengambil lampiran chat")
			return
		}
	}

	responseData, messages := buildChatHistory(laporan.ID, listChat, replies)

	c.JSON(http.StatusOK, gin.H{
		"status":   "success",
		"message":  "Riwayat chat berhasil diambil",
		"data":     responseData,
		"messages": messages,
	})
}

func SendPesanWarga(c *gin.Context) {
	laporanIDStr := c.Param("id")
	laporanID, errID := strconv.ParseUint(laporanIDStr, 10, 32)
	if errID != nil || laporanID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "ID laporan tidak valid",
		})
		return
	}

	roleStr, userID, ok := getAuthContext(c)
	if !ok {
		return
	}

	if roleStr != string(models.RoleWarga) {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  "error",
			"message": "Hanya warga yang dapat mengirim pesan melalui endpoint ini",
		})
		return
	}

	input, ok := readCitizenChatInput(c)
	if form := c.Request.MultipartForm; form != nil {
		defer form.RemoveAll()
	}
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

	var laporan models.LaporanKerusakan
	if err := config.DB.Where("id = ? AND deleted_at IS NULL", laporanID).First(&laporan).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Laporan tidak ditemukan",
		})
		return
	}

	if !utils.CekAksesLaporan(string(models.RoleWarga), userID, laporan) {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  "error",
			"message": "Ini bukan laporan milik anda",
		})
		return
	}

	newChat := models.RiwayatChat{
		LaporanKerusakanID: laporan.ID,
		UserID:             userID,
		Pesan:              input.text,
	}

	if !persistCitizenChat(c, &newChat, input) {
		return
	}

	// A profile read failure after commit must not make a successful send look retryable.
	var saved models.RiwayatChat
	if config.DB.WithContext(c.Request.Context()).Preload("User").First(&saved, newChat.ID).Error == nil {
		newChat.User = saved.User
	}

	KirimNotifikasiChatWarga(laporan)

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Pesan berhasil dikirim",
		"data":    FormatChatToResponse(newChat),
	})
}

func ReplyPesanAdmin(c *gin.Context) {
	chatIDStr := c.Param("chat_id")
	chatID, errID := strconv.ParseUint(chatIDStr, 10, 32)
	if errID != nil || chatID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "ID chat tidak valid",
		})
		return
	}

	roleStr, adminID, ok := getAuthContext(c)
	if !ok {
		return
	}

	if roleStr != string(models.RoleAdminPemdes) && roleStr != string(models.RoleAdminPu) && roleStr != string(models.RoleSuperAdmin) {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  "error",
			"message": "Anda tidak memiliki wewenang membalas chat",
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

	var chat models.RiwayatChat
	if err := config.DB.Where("id = ? AND deleted_at IS NULL", chatID).First(&chat).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": "error", "message": "Data chat tidak ditemukan"})
		return
	}

	var laporan models.LaporanKerusakan
	if err := config.DB.Where("id = ? AND deleted_at IS NULL", chat.LaporanKerusakanID).First(&laporan).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"status": "error", "message": "Laporan terkait chat ini tidak ditemukan"})
		return
	}

	if !utils.CekAksesLaporan(roleStr, adminID, laporan) {
		c.JSON(http.StatusForbidden, gin.H{"status": "error", "message": "Anda tidak memiliki wewenang membalas chat di wilayah/jenis jalan ini"})
		return
	}

	contentType := c.ContentType()
	var balasanText string
	var fileHeader *multipart.FileHeader
	var hasFile bool

	if strings.Contains(contentType, "application/json") {
		var input struct {
			Balasan string `json:"balasan"`
		}
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": "error", "message": "Format JSON tidak valid"})
			return
		}
		balasanText = input.Balasan
	} else {
		balasanText = c.PostForm("balasan")
		var errFile error
		fileHeader, errFile = c.FormFile("lampiran")
		if errFile == nil && fileHeader != nil {
			hasFile = true
		}
	}

	trimmedBalasan := strings.TrimSpace(balasanText)
	if !hasFile && trimmedBalasan == "" {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "message": "Balasan atau lampiran gambar tidak boleh kosong"})
		return
	}

	if len(trimmedBalasan) > 1000 {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "message": "Balasan terlalu panjang (maksimal 1000 karakter)"})
		return
	}

	var uploadedURL string
	var mimeType string
	var fileName string
	scope := utils.MediaScope{Purpose: utils.AdminChatAttachment, Owner: laporan.ID}

	if hasFile {
		if err := utils.ValidateImageFile(fileHeader); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": "error", "message": err.Error()})
			return
		}

		file, err := fileHeader.Open()
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"status": "error", "message": "Gagal membaca file lampiran"})
			return
		}
		buffer := make([]byte, 512)
		n, _ := file.Read(buffer)
		file.Close()

		detectedMime := http.DetectContentType(buffer[:n])
		detectedMime = strings.Split(detectedMime, ";")[0]
		mimeType = strings.TrimSpace(detectedMime)
		fileName = filepath.Base(fileHeader.Filename)

		var errUpload error
		uploadedURL, errUpload = chatAttachmentUploader(c.Request.Context(), fileHeader, scope)
		if errUpload != nil {
			c.JSON(utils.CloudinaryUploadStatus(errUpload), gin.H{"status": "error", "message": "Gagal mengunggah lampiran gambar ke server"})
			return
		}
	}

	reply := models.RiwayatChatBalasan{
		ChatID: chat.ID, SenderID: adminID, RecipientID: laporan.UserID,
		Pesan: trimmedBalasan, LampiranURL: uploadedURL, LampiranNama: fileName,
		LampiranMimeType: mimeType,
	}
	if err := config.DB.WithContext(c.Request.Context()).Create(&reply).Error; err != nil {
		if uploadedURL != "" {
			var linked int64
			if config.DB.Model(&models.RiwayatChatBalasan{}).Where("lampiran_url = ?", uploadedURL).Count(&linked).Error == nil && linked == 0 {
				_ = chatAttachmentDeleter(uploadedURL, scope)
			}
		}
		c.JSON(http.StatusInternalServerError, gin.H{"status": "error", "message": "Gagal menyimpan balasan chat"})
		return
	}

	KirimNotifikasiBalasanAdmin(laporan)

	// Preserve the reply response for existing clients. This projection never
	// updates the original database row.
	chat.AdminID = &adminID
	chat.Balasan = &trimmedBalasan
	chat.DibalasAt = &reply.CreatedAt
	chat.LampiranBalasanURL = &uploadedURL
	chat.LampiranBalasanNama = &fileName
	chat.LampiranBalasanMimeType = &mimeType
	c.JSON(http.StatusOK, gin.H{
		"status":        "success",
		"message":       "Balasan berhasil dikirim oleh Admin",
		"data":          FormatChatToResponse(chat),
		"message_event": appendedChatMessage(laporan.ID, reply),
	})
}

func GetAdminInbox(c *gin.Context) {
	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
		})
		return
	}

	roleStr, userID, ok := getAuthContext(c)
	if !ok {
		return
	}

	db := config.DB.WithContext(c.Request.Context())
	query := db.Table("riwayat_chat").
		Joins("JOIN laporan_kerusakan ON laporan_kerusakan.id = riwayat_chat.laporan_kerusakan_id").
		Where("riwayat_chat.deleted_at IS NULL").
		Where("laporan_kerusakan.deleted_at IS NULL")

	switch roleStr {
	case string(models.RoleAdminPemdes):
		var adminUser models.User
		if err := db.First(&adminUser, userID).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{
				"status":  "error",
				"message": "Data admin tidak ditemukan",
			})
			return
		}
		if adminUser.WilayahID == nil || *adminUser.WilayahID == 0 {
			c.JSON(http.StatusForbidden, gin.H{
				"status":  "error",
				"message": "Admin Pemdes belum memiliki wilayah",
			})
			return
		}
		query = query.Where("laporan_kerusakan.wilayah_id = ? AND laporan_kerusakan.jenis_jalan = ?", *adminUser.WilayahID, "desa")

	case string(models.RoleAdminPu):
		query = utils.ScopeAdminPUChat(query, userID)

	case string(models.RoleSuperAdmin):
		// Superadmin melihat seluruh percakapan

	default:
		c.JSON(http.StatusForbidden, gin.H{
			"status":  "error",
			"message": "Akses tidak diizinkan",
		})
		return
	}

	// Keep aggregation in the database instead of loading every message in the inbox.
	chatSummary := query.Select(`
		riwayat_chat.laporan_kerusakan_id,
		COUNT(*) AS total_pesan,
		SUM(CASE WHEN LENGTH(riwayat_chat.balasan) > 0 OR LENGTH(riwayat_chat.lampiran_balasan_url) > 0
			OR EXISTS (SELECT 1 FROM riwayat_chat_balasan WHERE chat_id = riwayat_chat.id)
			THEN 0 ELSE 1 END) AS jumlah_pesan_menunggu_balasan`).
		Group("riwayat_chat.laporan_kerusakan_id")
	latestChat := db.Table("riwayat_chat").Select("id").
		Where("laporan_kerusakan_id = laporan_kerusakan.id AND deleted_at IS NULL").
		Order("CASE WHEN LENGTH(balasan) > 0 OR LENGTH(lampiran_balasan_url) > 0 THEN COALESCE(dibalas_at, created_at) ELSE created_at END DESC, id DESC").Limit(1)
	latestReply := db.Table("riwayat_chat_balasan AS reply").Select("reply.id").
		Joins("JOIN riwayat_chat AS parent ON parent.id = reply.chat_id AND parent.deleted_at IS NULL").
		Where("parent.laporan_kerusakan_id = laporan_kerusakan.id").
		Order("reply.created_at DESC, reply.id DESC").Limit(1)

	var rows []struct {
		AdminInboxItem
		Pesan              string
		CreatedAt          *time.Time
		Balasan            *string
		DibalasAt          *time.Time
		LampiranBalasanURL *string
		ReplyText          *string
		ReplyAt            *time.Time
	}
	if err := db.Table("laporan_kerusakan").
		Select(`laporan_kerusakan.id AS laporan_id, laporan_kerusakan.judul AS judul_laporan,
			laporan_kerusakan.jenis_jalan, laporan_kerusakan.status AS status_laporan,
			laporan_kerusakan.wilayah_id, COALESCE(wilayah.nama, '') AS nama_wilayah,
			laporan_kerusakan.user_id, COALESCE(user.name, '') AS nama_warga,
			COALESCE(user.profile_photo, '') AS profile_photo,
			chat_summary.total_pesan, chat_summary.jumlah_pesan_menunggu_balasan,
			CASE WHEN last_chat.pesan = '' AND last_image.chat_id IS NOT NULL
				THEN 'Lampiran gambar' ELSE last_chat.pesan END AS pesan,
			last_chat.created_at, last_chat.balasan,
			last_chat.dibalas_at, last_chat.lampiran_balasan_url,
			last_reply.pesan AS reply_text, last_reply.created_at AS reply_at`).
		Joins("JOIN (?) AS chat_summary ON chat_summary.laporan_kerusakan_id = laporan_kerusakan.id", chatSummary).
		Joins("JOIN riwayat_chat AS last_chat ON last_chat.id = (?)", latestChat).
		Joins("LEFT JOIN riwayat_chat_lampiran_warga AS last_image ON last_image.chat_id = last_chat.id").
		Joins("LEFT JOIN riwayat_chat_balasan AS last_reply ON last_reply.id = (?)", latestReply).
		Joins("LEFT JOIN user ON user.id = laporan_kerusakan.user_id AND user.deleted_at IS NULL").
		Joins("LEFT JOIN wilayah ON wilayah.id = laporan_kerusakan.wilayah_id AND wilayah.deleted_at IS NULL").
		Order("laporan_kerusakan.id ASC").Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal mengambil daftar percakapan",
		})
		return
	}

	inboxList := make([]AdminInboxItem, 0, len(rows))
	for _, row := range rows {
		item := row.AdminInboxItem
		item.MenungguBalasanAdmin = item.JumlahPesanMenungguBalasan > 0
		item.IsiPesanTerakhir = row.Pesan
		lastAt := row.CreatedAt
		hasBalasanText := row.Balasan != nil && *row.Balasan != ""
		hasBalasanAttachment := row.LampiranBalasanURL != nil && *row.LampiranBalasanURL != ""
		if hasBalasanText || hasBalasanAttachment {
			if row.DibalasAt != nil {
				lastAt = row.DibalasAt
			}
			if hasBalasanText {
				item.IsiPesanTerakhir = *row.Balasan
			} else {
				item.IsiPesanTerakhir = "📎 Lampiran gambar"
			}
		}
		if row.ReplyAt != nil && (lastAt == nil || !row.ReplyAt.Before(*lastAt)) {
			lastAt = row.ReplyAt
			item.IsiPesanTerakhir = "Lampiran gambar"
			if row.ReplyText != nil && *row.ReplyText != "" {
				item.IsiPesanTerakhir = *row.ReplyText
			}
		}
		item.WaktuPesanTerakhir = utils.FormatTanggalIndo(lastAt)
		inboxList = append(inboxList, item)
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Daftar percakapan berhasil diambil",
		"data":    inboxList,
	})
}
