package superadmin

import (
	"net/http"
	"strconv"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func DeleteLaporanSpam(c *gin.Context) {
	idStr := c.Param("id")
	id, errID := strconv.ParseUint(idStr, 10, 32)
	if errID != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{
			"status":  "error",
			"message": "ID laporan tidak valid",
			"error":   "ID laporan tidak valid",
		})
		return
	}

	if config.DB == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"error":   "Koneksi database tidak tersedia",
			"message": "Koneksi database tidak tersedia",
		})
		return
	}

	var laporan models.LaporanKerusakan
	if err := config.DB.Where("id = ? AND deleted_at IS NULL", id).First(&laporan).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"status":  "error",
			"message": "Laporan kerusakan tidak ditemukan",
			"error":   "Laporan kerusakan tidak ditemukan",
		})
		return
	}

	if err := config.DB.Delete(&laporan).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"status":  "error",
			"message": "Gagal menghapus laporan kerusakan",
			"error":   "Gagal menghapus laporan kerusakan",
		})
		return
	}

	deleteUnusedReportAsset(laporan.ImageURL, utils.MediaScope{Purpose: utils.ReportPhoto, Owner: laporan.UserID})
	deleteUnusedReportAsset(laporan.FotoBukti, utils.MediaScope{Purpose: utils.RepairEvidence, Owner: laporan.ID})

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "Laporan '" + laporan.Judul + "' berhasil dihapus (ditandai spam)",
	})
}

func deleteUnusedReportAsset(url string, scope utils.MediaScope) {
	if url == "" {
		return
	}
	var linked int64
	db := config.DB.Session(&gorm.Session{Logger: logger.Discard})
	if db.Model(&models.LaporanKerusakan{}).Where("image_url = ? OR foto_bukti = ?", url, url).
		Count(&linked).Error == nil && linked == 0 {
		_ = utils.DeleteCloudinary(url, scope)
	}
}
