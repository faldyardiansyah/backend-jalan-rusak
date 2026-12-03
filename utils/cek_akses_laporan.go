package utils

import (
	"strings"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"

	"gorm.io/gorm"
)

// ScopeAdminPUChat applies the database-backed assignment to inbox and
// single-report operations. The query must include laporan_kerusakan.
func ScopeAdminPUChat(query *gorm.DB, adminID uint) *gorm.DB {
	return query.Where("laporan_kerusakan.jenis_jalan = ?", "kabupaten").
		Where(`EXISTS (
			SELECT 1 FROM admin_pu_chat_wilayah AS grant_row
			JOIN user AS actor ON actor.id = grant_row.admin_id AND actor.deleted_at IS NULL
			JOIN wilayah AS region ON region.id = grant_row.wilayah_id AND region.deleted_at IS NULL
			WHERE grant_row.admin_id = ? AND actor.role = ?
				AND grant_row.wilayah_id = laporan_kerusakan.wilayah_id
		)`, adminID, models.RoleAdminPu)
}

// CekAksesLaporan memvalidasi apakah role dan user tertentu berhak mengakses laporan kerusakan
func CekAksesLaporan(role string, userID uint, laporan models.LaporanKerusakan) bool {
	if laporan.ID == 0 || userID == 0 || laporan.DeletedAt.Valid {
		return false
	}

	jenisJalan := strings.ToLower(laporan.JenisJalan)

	switch role {
	case string(models.RoleWarga):
		return laporan.UserID == userID

	case string(models.RoleAdminPemdes):
		if jenisJalan != "desa" {
			return false
		}

		if config.DB == nil {
			return false
		}

		var admin models.User
		if err := config.DB.First(&admin, userID).Error; err != nil {
			return false
		}
		return admin.WilayahID != nil && *admin.WilayahID > 0 && laporan.WilayahID > 0 && *admin.WilayahID == laporan.WilayahID

	case string(models.RoleAdminPu):
		if jenisJalan != "kabupaten" || config.DB == nil {
			return false
		}
		var scopedReport models.LaporanKerusakan
		return ScopeAdminPUChat(config.DB.Model(&models.LaporanKerusakan{}), userID).
			Select("laporan_kerusakan.id").
			Where("laporan_kerusakan.id = ?", laporan.ID).
			Take(&scopedReport).Error == nil

	case string(models.RoleSuperAdmin):
		return true

	default:
		return false
	}
}
