package warga

import (
	"context"
	"errors"
	"io"
	"net/http"

	"backend-jalan-rusak/services"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
)

func AnalyzeRoadDamage(c *gin.Context) {
	const maxPhoto = utils.MaxUploadImageSizeBytes
	const maxBody = maxPhoto + 64*1024 // Include multipart delimiters and headers.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBody)
	if err := c.Request.ParseMultipartForm(maxBody); err != nil {
		var limitErr *http.MaxBytesError
		if errors.As(err, &limitErr) {
			analysisError(c, http.StatusRequestEntityTooLarge, "Ukuran foto maksimal 5 MiB")
			return
		}
		analysisError(c, http.StatusBadRequest, "Unggah satu foto dengan format multipart")
		return
	}
	form := c.Request.MultipartForm
	defer form.RemoveAll()

	photos := form.File["foto"]
	if len(photos) != 1 {
		analysisError(c, http.StatusBadRequest, "Unggah satu foto untuk dianalisis")
		return
	}
	header := photos[0]
	if header.Size > maxPhoto {
		analysisError(c, http.StatusRequestEntityTooLarge, "Ukuran foto maksimal 5 MiB")
		return
	}
	if err := utils.ValidateImageFile(header); err != nil {
		analysisError(c, http.StatusBadRequest, "Foto tidak valid untuk dianalisis")
		return
	}
	file, err := header.Open()
	if err != nil {
		analysisError(c, http.StatusBadRequest, "Foto tidak dapat dibaca")
		return
	}
	defer file.Close()
	photo, err := io.ReadAll(file)
	if err != nil {
		analysisError(c, http.StatusBadRequest, "Foto tidak dapat dibaca")
		return
	}

	result, err := services.AnalyzeRoadDamage(c.Request.Context(), photo)
	switch {
	case err == nil:
		c.JSON(http.StatusOK, gin.H{"status": "success", "data": result})
	case errors.Is(err, context.Canceled):
		return
	case errors.Is(err, context.DeadlineExceeded):
		analysisError(c, http.StatusGatewayTimeout, "Analisis foto membutuhkan waktu terlalu lama")
	case errors.Is(err, services.ErrGroqUnavailable):
		analysisError(c, http.StatusServiceUnavailable, "Layanan analisis foto belum tersedia")
	case errors.Is(err, services.ErrGroqRateLimited):
		analysisError(c, http.StatusTooManyRequests, "Layanan analisis foto sedang sibuk. Coba lagi sebentar.")
	case errors.Is(err, services.ErrGroqPhotoTooLarge):
		analysisError(c, http.StatusRequestEntityTooLarge, "Ukuran foto maksimal 5 MiB")
	case errors.Is(err, services.ErrGroqUnsupportedPhoto):
		analysisError(c, http.StatusUnsupportedMediaType, "Gunakan foto berformat JPEG atau PNG untuk analisis")
	case errors.Is(err, services.ErrGroqInvalidPhoto):
		analysisError(c, http.StatusBadRequest, "Foto tidak valid untuk dianalisis")
	default:
		analysisError(c, http.StatusBadGateway, "Layanan analisis foto sedang bermasalah")
	}
}

func analysisError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"status": "error", "message": message})
}
