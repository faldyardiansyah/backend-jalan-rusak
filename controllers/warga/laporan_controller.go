package warga

import (
	"errors"
	"fmt"
	"math"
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

var (
	// LaporanUploader menggunakan utils.UploadCloudinary existing, dapat di-override pada unit test
	LaporanUploader      = utils.UploadCloudinary
	LaporanDeleter       = utils.DeleteCloudinary
	reportReverseGeocode = utils.ReverseGeocodeOSM
)

type LaporanResponse struct {
	ID                         uint       `json:"id"`
	UserID                     uint       `json:"user_id"`
	Judul                      string     `json:"judul"`
	Deskripsi                  string     `json:"deskripsi"`
	Latitude                   float64    `json:"latitude"`
	Longitude                  float64    `json:"longitude"`
	ImageURL                   string     `json:"image_url"`
	TipeKerusakan              string     `json:"tipe_kerusakan"`
	Status                     string     `json:"status"`
	Severity                   *string    `json:"severity"`
	SeverityVerificationStatus string     `json:"severity_verification_status"`
	SeverityVerifiedBy         *uint      `json:"severity_verified_by"`
	SeverityVerifiedAt         *time.Time `json:"severity_verified_at"`
	SeverityLegacy             *string    `json:"severity_legacy"`
	models.ReportAI
	WaktuLaporan    string `json:"waktu_laporan"`
	FotoBukti       string `json:"foto_bukti,omitempty"`
	CatatanAdmin    string `json:"catatan_admin,omitempty"`
	WilayahID       uint   `json:"wilayah_id"`
	WilayahNama     string `json:"wilayah_nama"`
	JenisJalan      string `json:"jenis_jalan"`
	KewenanganJalan string `json:"kewenangan_jalan"`
}

func FormatLaporanToResponse(lap models.LaporanKerusakan) LaporanResponse {
	kewenangan := "Belum terverifikasi"
	switch strings.ToLower(strings.TrimSpace(lap.JenisJalan)) {
	case "desa":
		kewenangan = "Pemerintah Desa (Pemdes)"
	case "kabupaten":
		kewenangan = "Pemerintah Kabupaten (Kab. Indramayu)"
	case "provinsi":
		kewenangan = "Pemerintah Provinsi (Provinsi Jawa Barat)"
	case "nasional":
		kewenangan = "Pemerintah Pusat (Nasional RI / PUPR)"
	}

	return LaporanResponse{
		ID:                         lap.ID,
		UserID:                     lap.UserID,
		WilayahID:                  lap.WilayahID,
		WilayahNama:                lap.Wilayah.Nama,
		JenisJalan:                 lap.JenisJalan,
		KewenanganJalan:            kewenangan,
		Judul:                      lap.Judul,
		Deskripsi:                  lap.Deskripsi,
		Latitude:                   lap.Latitude,
		Longitude:                  lap.Longitude,
		ImageURL:                   lap.ImageURL,
		TipeKerusakan:              lap.TipeKerusakan,
		Status:                     lap.Status,
		Severity:                   lap.Severity,
		SeverityVerificationStatus: lap.SeverityVerificationStatus,
		SeverityVerifiedBy:         lap.SeverityVerifiedBy,
		SeverityVerifiedAt:         lap.SeverityVerifiedAt,
		SeverityLegacy:             lap.SeverityLegacy,
		ReportAI:                   lap.ReportAI,
		WaktuLaporan:               utils.FormatTanggalIndo(&lap.CreatedAt),
		FotoBukti:                  lap.FotoBukti,
		CatatanAdmin:               lap.CatatanAdmin,
	}
}

func CreateLaporan(c *gin.Context) {
	userIDVal, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"message": "User ID tidak ditemukan",
		})
		return
	}

	var userID uint
	switch v := userIDVal.(type) {
	case uint:
		userID = v
	case float64:
		userID = uint(v)
	case int:
		userID = uint(v)
	}

	if userID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"message": "User ID tidak valid",
		})
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, utils.MaxUploadImageSizeBytes+128*1024)
	judul := strings.TrimSpace(c.PostForm("judul"))
	if judul == "" || len(judul) > 150 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Judul wajib diisi dan maksimal 150 karakter",
		})
		return
	}

	deskripsi := strings.TrimSpace(c.PostForm("deskripsi"))
	if deskripsi == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Deskripsi laporan tidak boleh kosong",
		})
		return
	}

	tipeKerusakan := strings.TrimSpace(c.PostForm("tipe_kerusakan"))
	if tipeKerusakan == "" || len(tipeKerusakan) > 150 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Tipe kerusakan wajib diisi dan maksimal 150 karakter",
		})
		return
	}

	lat, err := strconv.ParseFloat(c.PostForm("latitude"), 64)
	if err != nil || math.IsNaN(lat) || math.IsInf(lat, 0) || lat < -90 || lat > 90 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Latitude tidak valid",
		})
		return
	}

	lng, err := strconv.ParseFloat(c.PostForm("longitude"), 64)
	if err != nil || math.IsNaN(lng) || math.IsInf(lng, 0) || lng < -180 || lng > 180 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Longitude tidak valid",
		})
		return
	}

	wilayahIDStr := c.PostForm("wilayah_id")
	var wilayahID uint

	if wilayahIDStr != "" {
		id, err := strconv.ParseUint(wilayahIDStr, 10, 32)
		if err != nil || id == 0 {
			c.JSON(http.StatusBadRequest, gin.H{
				"status":  "error",
				"message": "Wilayah ID tidak valid",
			})
			return
		}
		wilayahID = uint(id)
	}

	fileHeader, err := c.FormFile("foto")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Foto laporan wajib diunggah",
		})
		return
	}

	if err := utils.ValidateImageFile(fileHeader); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": err.Error(),
		})
		return
	}

	ai, err := parseReportAI(c.PostForm)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"status": "error", "message": err.Error()})
		return
	}

	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
		})
		return
	}

	// Keep report coordinates and descriptions out of SQL traces, including failed inserts.
	db := config.DB.Session(&gorm.Session{Logger: logger.Discard})
	namaWilayahOSM, jenisJalanOSM, errOSM := reportReverseGeocode(lat, lng)

	if wilayahID == 0 && errOSM == nil {
		wilayah, err := utils.FindWilayahByNama(db, namaWilayahOSM)
		if err == nil {
			wilayahID = wilayah.ID
		}
	}

	if wilayahID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Wilayah tidak ditemukan, silakan pilih manual",
		})
		return
	}

	var targetWilayah models.Wilayah
	if err := db.Where(
		"id = ? AND deleted_at IS NULL",
		wilayahID,
	).First(&targetWilayah).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Wilayah tidak valid atau sudah tidak aktif",
		})
		return
	}

	jenisJalan := strings.ToLower(strings.TrimSpace(jenisJalanOSM))

	switch jenisJalan {
	case "desa", "kabupaten", "provinsi", "nasional":
	default:
		jenisJalan = "belum_pasti"
	}

	scope := utils.MediaScope{Purpose: utils.ReportPhoto, Owner: userID}
	imageURL, err := LaporanUploader(c.Request.Context(), fileHeader, scope)
	if err != nil {
		c.JSON(utils.CloudinaryUploadStatus(err), gin.H{
			"status":  "error",
			"message": "Gagal upload foto",
		})
		return
	}

	laporan := models.LaporanKerusakan{
		UserID:                     userID,
		Judul:                      judul,
		JenisJalan:                 jenisJalan,
		WilayahID:                  wilayahID,
		Deskripsi:                  deskripsi,
		Latitude:                   lat,
		Longitude:                  lng,
		ImageURL:                   imageURL,
		TipeKerusakan:              tipeKerusakan,
		SeverityVerificationStatus: models.SeverityPending,
		ReportAI:                   ai,
		Status:                     "menunggu",
	}

	if err := db.Create(&laporan).Error; err != nil {
		var linked int64
		if db.Model(&models.LaporanKerusakan{}).Where("image_url = ?", imageURL).Count(&linked).Error == nil && linked == 0 {
			_ = LaporanDeleter(imageURL, scope)
		}
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal menyimpan laporan",
		})
		return
	}

	db.
		Preload("User").
		Preload("Wilayah").
		First(&laporan, laporan.ID)

	KirimNotifikasiLaporanBaru(laporan)

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Laporan berhasil dikirim",
		"data":    FormatLaporanToResponse(laporan),
	})
}

func GetLaporanByID(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "ID laporan tidak valid",
			"error":   "ID laporan tidak valid",
		})
		return
	}

	userIDVal, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"message": "User ID tidak ditemukan",
			"error":   "User ID tidak ditemukan",
		})
		return
	}

	var userID uint
	switch v := userIDVal.(type) {
	case uint:
		userID = v
	case float64:
		userID = uint(v)
	case int:
		userID = uint(v)
	}

	if userID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"message": "User ID tidak valid",
			"error":   "User ID tidak valid",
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

	var laporan models.LaporanKerusakan
	if err := config.DB.Preload("User").Preload("Wilayah").Where("id = ? AND deleted_at IS NULL", id).First(&laporan).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Laporan tidak ditemukan",
			"error":   "Laporan tidak ditemukan",
		})
		return
	}

	if laporan.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{
			"status":  "error",
			"message": "Anda tidak memiliki akses ke laporan ini",
			"error":   "Anda tidak memiliki akses ke laporan ini",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Detail laporan berhasil diambil",
		"data":    FormatLaporanToResponse(laporan),
	})
}

func KirimNotifikasiLaporanBaru(laporan models.LaporanKerusakan) {
	if config.DB == nil || laporan.ID == 0 {
		return
	}

	var adminTujuan []models.User

	// Semua laporan tetap masuk ke Superadmin untuk pemantauan.
	if err := config.DB.
		Where("role = ?", models.RoleSuperAdmin).
		Find(&adminTujuan).Error; err != nil {
		fmt.Printf("[ROADIS NOTIF] Gagal mengambil Superadmin: %v\n", err)
		return
	}

	jenisJalan := strings.ToLower(strings.TrimSpace(laporan.JenisJalan))
	var adminTeknis []models.User

	switch jenisJalan {
	case "nasional", "provinsi", "kabupaten":
		// Kewenangan ini diarahkan ke admin PU sesuai struktur aplikasi saat ini.
		if err := config.DB.
			Where("role = ?", models.RoleAdminPu).
			Find(&adminTeknis).Error; err != nil {
			fmt.Printf("[ROADIS NOTIF] Gagal mengambil admin PU: %v\n", err)
		}

	case "desa", "belum_pasti", "":
		// Jalan desa atau jalan yang belum terverifikasi diarahkan
		// ke Pemdes pada wilayah yang dipilih saat membuat laporan.
		if laporan.WilayahID > 0 {
			if err := config.DB.
				Where(
					"role = ? AND wilayah_id = ?",
					models.RoleAdminPemdes,
					laporan.WilayahID,
				).
				Find(&adminTeknis).Error; err != nil {
				fmt.Printf("[ROADIS NOTIF] Gagal mengambil admin Pemdes: %v\n", err)
			}
		}
	}

	semuaAdmin := append(adminTujuan, adminTeknis...)
	seen := make(map[uint]bool)

	pengirim := "Warga"
	if nama := strings.TrimSpace(laporan.User.Name); nama != "" {
		pengirim = nama
	}

	for _, admin := range semuaAdmin {
		if admin.ID == 0 || seen[admin.ID] {
			continue
		}
		seen[admin.ID] = true

		notifikasi := models.Notifikasi{
			UserID:    admin.ID,
			LaporanID: laporan.ID,
			Judul:     "Laporan Baru Masuk",
			Pesan:     "Laporan baru telah dikirimkan oleh " + pengirim,
		}

		if err := config.DB.Create(&notifikasi).Error; err != nil {
			fmt.Printf(
				"[ROADIS NOTIF] Gagal membuat notifikasi untuk user %d: %v\n",
				admin.ID,
				err,
			)
		}
	}
}

func GetRiwayatLaporan(c *gin.Context) {
	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Koneksi database tidak tersedia",
			"error":   "Koneksi database tidak tersedia",
		})
		return
	}

	userIDVal, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"error":   "User tidak terautentikasi",
			"message": "User tidak terautentikasi",
		})
		return
	}

	var userID uint
	switch v := userIDVal.(type) {
	case uint:
		userID = v
	case float64:
		userID = uint(v)
	case int:
		userID = uint(v)
	}

	if userID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"error":   "User ID tidak valid",
			"message": "User ID tidak valid",
		})
		return
	}

	var listLaporan []models.LaporanKerusakan

	if err := config.DB.
		Preload("User").
		Preload("Wilayah").
		Where("user_id = ? AND deleted_at IS NULL", userID).
		Order("created_at DESC").
		Find(&listLaporan).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"error":   "Gagal mengambil riwayat laporan",
			"message": "Gagal mengambil riwayat laporan",
		})
		return
	}

	responseData := make([]LaporanResponse, 0)

	for _, lap := range listLaporan {
		responseData = append(responseData, FormatLaporanToResponse(lap))
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Riwayat laporan berhasil diambil",
		"data":    responseData,
	})
}

type MapMarkerResponse struct {
	ID            uint    `json:"id"`
	Latitude      float64 `json:"latitude"`
	Longitude     float64 `json:"longitude"`
	TipeKerusakan string  `json:"tipe_kerusakan"`
	Status        string  `json:"status"`
	Severity      *string `json:"severity"`
	JenisJalan    string  `json:"jenis_jalan"`
	WilayahNama   string  `json:"wilayah_nama"`
}

func publicDamageCategory(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "retak buaya":
		return "Retak Buaya"
	case "retak tepi":
		return "Retak Tepi"
	case "retak memanjang":
		return "Retak Memanjang"
	case "tambalan":
		return "Tambalan"
	case "lubang", "lubang jalan":
		return "Lubang Jalan"
	case "jalan bergelombang":
		return "Jalan Bergelombang"
	case "retak melintang":
		return "Retak Melintang"
	case "retak":
		return "Retak"
	case "amblas":
		return "Amblas"
	default:
		return "Kerusakan jalan"
	}
}

func GetAllLaporanPeta(c *gin.Context) {
	userIDVal, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"message": "User tidak terautentikasi",
		})
		return
	}

	var userID uint
	switch v := userIDVal.(type) {
	case uint:
		userID = v
	case float64:
		userID = uint(v)
	case int:
		userID = uint(v)
	}

	if userID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"message": "User ID tidak valid",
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

	// Apply publication policy before loading records. A requested status can
	// narrow the public set, while omitting it still returns public markers only.
	query := config.DB.WithContext(c.Request.Context()).Table("laporan_kerusakan").
		Select(`laporan_kerusakan.id, latitude, longitude, tipe_kerusakan, status,
			CASE WHEN severity_verification_status = 'verified' THEN severity END AS severity,
			jenis_jalan, COALESCE(wilayah.nama, '') AS wilayah_nama`).
		Joins("LEFT JOIN wilayah ON wilayah.id = laporan_kerusakan.wilayah_id AND wilayah.deleted_at IS NULL").
		Where("laporan_kerusakan.deleted_at IS NULL").
		Where("laporan_kerusakan.status IN ?", []string{"proses", "selesai"})

	if status := strings.ToLower(strings.TrimSpace(c.Query("status"))); status != "" && status != "all" {
		query = query.Where("laporan_kerusakan.status = ?", status)
	}
	if jenisJalan := strings.ToLower(strings.TrimSpace(c.Query("jenis_jalan"))); jenisJalan != "" && jenisJalan != "all" {
		query = query.Where("laporan_kerusakan.jenis_jalan = ?", jenisJalan)
	}
	if wilayahIDStr := strings.TrimSpace(c.Query("wilayah_id")); wilayahIDStr != "" {
		if wID, err := strconv.ParseUint(wilayahIDStr, 10, 32); err == nil && wID > 0 {
			query = query.Where("laporan_kerusakan.wilayah_id = ?", uint(wID))
		}
	}

	var markers []MapMarkerResponse
	if err := query.Order("laporan_kerusakan.id ASC").Scan(&markers).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal mengambil data laporan untuk peta",
		})
		return
	}

	responseData := make([]MapMarkerResponse, 0, len(markers))
	for _, marker := range markers {
		if (marker.Status == "proses" || marker.Status == "selesai") &&
			utils.IsValidCoordinate(marker.Latitude, marker.Longitude) {
			marker.TipeKerusakan = publicDamageCategory(marker.TipeKerusakan)
			if marker.Severity != nil && !models.ValidSeverity(*marker.Severity) {
				marker.Severity = nil
			}
			responseData = append(responseData, marker)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Semua laporan berhasil diambil",
		"data":    responseData,
	})
}

// GetPublicLaporanByID mengembalikan detail laporan publik (status proses/selesai) untuk tampilan peta tanpa PII pelapor.
func GetPublicLaporanByID(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "ID laporan tidak valid",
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

	var laporan models.LaporanKerusakan
	if err := config.DB.WithContext(c.Request.Context()).
		Preload("Wilayah").
		Where("id = ? AND deleted_at IS NULL AND status IN ?", id, []string{"proses", "selesai"}).
		First(&laporan).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Laporan publik tidak ditemukan",
		})
		return
	}

	resp := FormatLaporanToResponse(laporan)
	resp.UserID = 0
	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Detail laporan publik berhasil diambil",
		"data":    resp,
	})
}

func CekJalan(c *gin.Context) {
	latStr := strings.TrimSpace(c.Query("latitude"))
	lngStr := strings.TrimSpace(c.Query("longitude"))

	lat, errLat := strconv.ParseFloat(latStr, 64)
	lng, errLng := strconv.ParseFloat(lngStr, 64)

	if errLat != nil || errLng != nil ||
		math.IsNaN(lat) || math.IsInf(lat, 0) ||
		math.IsNaN(lng) || math.IsInf(lng, 0) ||
		lat < -90 || lat > 90 ||
		lng < -180 || lng > 180 {

		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Latitude atau longitude tidak valid",
			"data":    nil,
		})
		return
	}

	// Memeriksa apakah terdapat jalan dalam radius 20 meter.
	hasil, err := utils.ValidasiJarakJalanOSM(lat, lng)

	if err != nil {
		fmt.Printf("[ROADIS CEK JALAN] Gagal: %v\n", err)

		// Layanan OSM gagal: BUKAN berarti jalan tidak ada.
		if errors.Is(err, utils.ErrOSMTidakTersedia) {
			c.Header("Retry-After", "10")
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"status":  "error",
				"kode":    "layanan_tidak_tersedia",
				"message": "Layanan data jalan (OpenStreetMap) sedang sibuk. Silakan coba lagi beberapa saat.",
				"data":    nil,
			})
			return
		}

		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal memeriksa jalan",
			"data":    nil,
		})
		return
	}

	if !hasil.Terdeteksi {
		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"message": "Jalan tidak ditemukan dalam radius 20 meter",
			"data":    hasil,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": hasil.Keterangan,
		"data":    hasil,
	})
}

func DeleteLaporanWarga(c *gin.Context) {
	userIDVal, exists := c.Get("user_id")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"status":  "error",
			"message": "User tidak terautentikasi",
		})
		return
	}
	var userID uint
	switch v := userIDVal.(type) {
	case uint:
		userID = v
	case float64:
		userID = uint(v)
	case int:
		userID = uint(v)
	}
	if userID == 0 || config.DB == nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "User ID tidak valid atau koneksi database tidak tersedia",
		})
		return
	}

	// ini untuk ambil valisasi id dari url 
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "ID laporan tidak valid",
		})
		return
	}

	db := config.DB.WithContext(c.Request.Context())

	//  cari laporan milik user yang bersangkutan
	var laporan models.LaporanKerusakan
	if err := db.Where("id = ? AND user_id = ? AND deleted_at IS NULL", uint(id), userID).First(&laporan).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Laporan tidak ditemukan atau bukan milik Anda",
		})
		return
	}

	// tolak hapus jika laporan sudah di proses atau selesai
	status := strings.ToLower(strings.TrimSpace(laporan.Status))
	if status == "proses" || status == "selesai" {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "Laporan yang sedang diproses atau selesai tidak dapat dihapus",
		})
		return
	}

	// hapus laporan dari database
	if err := db.Delete(&laporan).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal menghapus laporan",
		})
		return
	}

	// hapus file foto dari storage VPS agar disk tak penuh 
	if laporan.ImageURL != "" {
		_ = LaporanDeleter(laporan.ImageURL, utils.MediaScope{Purpose: utils.ReportPhoto, Owner: userID})
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Laporan berhasil dihapus",
	})
}