package admin

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	confirmAI        = "confirm_ai"
	correctAI        = "correct_ai"
	manualAssessment = "manual_assessment"
)

type severityDecisionRequest struct {
	Decision string `json:"decision" form:"decision"`
	Severity string `json:"severity" form:"severity"`
	Note     string `json:"note" form:"note"`
}

func (req *severityDecisionRequest) validate() error {
	req.Decision = strings.ToLower(strings.TrimSpace(req.Decision))
	req.Severity = strings.ToLower(strings.TrimSpace(req.Severity))
	req.Note = strings.TrimSpace(req.Note)
	if !utf8.ValidString(req.Note) || len(req.Note) > 65535 {
		return errors.New("note harus berupa teks UTF-8 maksimal 65535 byte")
	}
	switch req.Decision {
	case confirmAI:
		return nil
	case correctAI, manualAssessment:
		if !models.ValidSeverity(req.Severity) {
			return errors.New("severity harus ringan, sedang, atau berat")
		}
		if req.Note == "" {
			return errors.New("note wajib diisi untuk koreksi AI atau penilaian manual")
		}
		return nil
	default:
		return errors.New("decision harus confirm_ai, correct_ai, atau manual_assessment")
	}
}

type reportHTTPError struct {
	status  int
	message string
}

func (e *reportHTTPError) Error() string { return e.message }

func writeReportError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"status": "error", "message": message, "error": message})
}

// scopeAdminReportRead is shared by report detail and severity history.
func scopeAdminReportRead(query *gorm.DB, role models.UserRole, userID uint) (*gorm.DB, error) {
	switch role {
	case models.RoleAdminPemdes:
		var admin models.User
		if err := query.Session(&gorm.Session{NewDB: true}).Select("id", "wilayah_id").First(&admin, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, &reportHTTPError{http.StatusNotFound, "Data admin tidak ditemukan"}
			}
			return nil, err
		}
		if admin.WilayahID == nil || *admin.WilayahID == 0 {
			return nil, &reportHTTPError{http.StatusForbidden, "Admin Pemdes belum memiliki wilayah"}
		}
		return query.Where("laporan_kerusakan.wilayah_id = ? AND laporan_kerusakan.jenis_jalan = ?", *admin.WilayahID, "desa"), nil
	case models.RoleAdminPu, models.RoleSuperAdmin:
		return query, nil
	default:
		return nil, &reportHTTPError{http.StatusForbidden, "Akses tidak diizinkan"}
	}
}

func severityReportRequest(c *gin.Context) (uint, uint, models.UserRole, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		writeReportError(c, http.StatusBadRequest, "ID laporan tidak valid")
		return 0, 0, "", false
	}
	userID := c.GetUint("user_id")
	role := models.UserRole(c.GetString("role"))
	if userID == 0 || role == "" {
		writeReportError(c, http.StatusUnauthorized, "User tidak terautentikasi")
		return 0, 0, "", false
	}
	switch role {
	case models.RoleAdminPemdes, models.RoleAdminPu, models.RoleSuperAdmin:
		return uint(id), userID, role, true
	default:
		writeReportError(c, http.StatusForbidden, "Akses tidak diizinkan")
		return 0, 0, "", false
	}
}

func canVerifySeverity(admin models.User, report models.LaporanKerusakan) bool {
	switch admin.Role {
	case models.RoleAdminPemdes:
		return strings.EqualFold(report.JenisJalan, "desa") && admin.WilayahID != nil &&
			*admin.WilayahID != 0 && *admin.WilayahID == report.WilayahID
	case models.RoleAdminPu:
		return strings.EqualFold(report.JenisJalan, "kabupaten")
	case models.RoleSuperAdmin:
		return true
	default:
		return false
	}
}

func UpdateSeverityLaporan(c *gin.Context) {
	id, userID, role, ok := severityReportRequest(c)
	if !ok {
		return
	}
	var req severityDecisionRequest
	if err := c.ShouldBind(&req); err != nil {
		writeReportError(c, http.StatusBadRequest, "Format keputusan penilaian tidak valid")
		return
	}
	if err := req.validate(); err != nil {
		writeReportError(c, http.StatusBadRequest, err.Error())
		return
	}
	if config.DB == nil {
		writeReportError(c, http.StatusInternalServerError, "Koneksi database tidak tersedia")
		return
	}

	var report models.LaporanKerusakan
	err := config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var admin models.User
		if err := tx.Select("id", "name", "role", "wilayah_id").First(&admin, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return &reportHTTPError{http.StatusForbidden, "Akun admin tidak tersedia"}
			}
			return err
		}
		if admin.Role != role {
			return &reportHTTPError{http.StatusForbidden, "Akses tidak diizinkan"}
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Preload("User").Preload("Wilayah").First(&report, id).Error; err != nil {
			return err
		}
		if !canVerifySeverity(admin, report) {
			return &reportHTTPError{http.StatusForbidden, "Anda tidak memiliki akses untuk menilai keparahan laporan ini"}
		}

		severity := req.Severity
		if req.Decision == confirmAI || req.Decision == correctAI {
			if report.AISeverityEstimate == nil || !models.ValidSeverity(*report.AISeverityEstimate) {
				return &reportHTTPError{http.StatusBadRequest, "Estimasi keparahan AI tidak tersedia"}
			}
			if req.Decision == confirmAI {
				severity = *report.AISeverityEstimate
			}
		}
		verifiedAt := time.Now().UTC().Truncate(time.Millisecond)
		audit := models.RiwayatPenilaianSeverity{
			LaporanID:          report.ID,
			PreviousSeverity:   report.Severity,
			NewSeverity:        severity,
			AISeverityEstimate: report.AISeverityEstimate,
			Decision:           req.Decision,
			AdminID:            admin.ID,
			AdminName:          admin.Name,
			AdminRole:          admin.Role,
			Note:               req.Note,
			VerifiedAt:         verifiedAt,
		}
		if err := tx.Model(&report).Updates(map[string]any{
			"severity":                     &severity,
			"severity_verification_status": models.SeverityVerified,
			"severity_verified_by":         &admin.ID,
			"severity_verified_at":         &verifiedAt,
		}).Error; err != nil {
			return err
		}
		return tx.Create(&audit).Error
	})
	if err != nil {
		writeSeverityOperationError(c, err, "Gagal menyimpan penilaian keparahan laporan")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Penilaian keparahan laporan berhasil disimpan",
		"data":    report,
	})
}

func GetRiwayatPenilaianSeverity(c *gin.Context) {
	id, userID, role, ok := severityReportRequest(c)
	if !ok {
		return
	}
	if config.DB == nil {
		writeReportError(c, http.StatusInternalServerError, "Koneksi database tidak tersedia")
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	query, err := scopeAdminReportRead(db.Model(&models.LaporanKerusakan{}), role, userID)
	if err == nil {
		var report models.LaporanKerusakan
		err = query.Select("laporan_kerusakan.id").First(&report, id).Error
	}
	if err != nil {
		writeSeverityOperationError(c, err, "Gagal memeriksa akses laporan")
		return
	}

	history := make([]models.RiwayatPenilaianSeverity, 0)
	if err := db.Where("laporan_id = ?", id).Order("verified_at ASC, id ASC").Find(&history).Error; err != nil {
		writeReportError(c, http.StatusInternalServerError, "Gagal mengambil riwayat penilaian keparahan laporan")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Riwayat penilaian keparahan laporan berhasil diambil",
		"data":    history,
		"total":   len(history),
	})
}

func writeSeverityOperationError(c *gin.Context, err error, fallbackMessage string) {
	var expected *reportHTTPError
	switch {
	case errors.As(err, &expected):
		writeReportError(c, expected.status, expected.message)
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeReportError(c, http.StatusNotFound, "Laporan tidak ditemukan")
	default:
		writeReportError(c, http.StatusInternalServerError, fallbackMessage)
	}
}
