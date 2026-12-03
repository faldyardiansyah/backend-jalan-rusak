package warga

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/utils"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestReportUploadDoesNotLeaveIncompleteRecord(t *testing.T) {
	for _, tc := range []struct {
		name        string
		uploadErr   error
		linked      int
		wantStatus  int
		wantCleanup bool
	}{
		{"upload rejected", errors.New("provider failure"), 0, http.StatusInternalServerError, false},
		{"upload timeout", context.DeadlineExceeded, 0, http.StatusGatewayTimeout, false},
		{"storage rollback", nil, 0, http.StatusInternalServerError, true},
		{"connection failure with linked asset", nil, 1, http.StatusInternalServerError, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			connection, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer connection.Close()
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: connection, SkipInitializeWithVersion: true}), &gorm.Config{
				DisableAutomaticPing: true, SkipDefaultTransaction: true,
				NamingStrategy: schema.NamingStrategy{SingularTable: true},
			})
			if err != nil {
				t.Fatal(err)
			}
			previousDB, originalGeocode := config.DB, reportReverseGeocode
			originalUpload, originalDelete := LaporanUploader, LaporanDeleter
			t.Cleanup(func() {
				config.DB, reportReverseGeocode = previousDB, originalGeocode
				LaporanUploader, LaporanDeleter = originalUpload, originalDelete
			})
			config.DB = db
			reportReverseGeocode = func(float64, float64) (string, string, error) { return "", "desa", nil }
			const uploaded = "https://media.example.invalid/synthetic.png"
			wantScope := utils.MediaScope{Purpose: utils.ReportPhoto, Owner: 7}
			LaporanUploader = func(_ context.Context, _ *multipart.FileHeader, scope utils.MediaScope) (string, error) {
				if scope != wantScope {
					t.Errorf("incorrect report owner: %v", scope)
				}
				if tc.uploadErr != nil {
					return "", tc.uploadErr
				}
				return uploaded, nil
			}
			cleaned := false
			LaporanDeleter = func(fileURL string, scope utils.MediaScope) error {
				if fileURL != uploaded || scope != wantScope {
					t.Fatal("cleanup targeted an unrelated image")
				}
				cleaned = true
				return nil
			}
			mock.ExpectQuery("SELECT .*FROM .wilayah.").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(3))
			if tc.uploadErr == nil {
				mock.ExpectExec("INSERT INTO .laporan_kerusakan.").WillReturnError(errors.New("synthetic SQL failure"))
				mock.ExpectQuery("SELECT count\\(\\*\\) FROM .laporan_kerusakan.").WithArgs(uploaded).
					WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(tc.linked))
			}
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			fields := map[string]string{
				"judul": "Laporan sintetis", "deskripsi": "Deskripsi dari fixture pengujian",
				"tipe_kerusakan": "Lubang Jalan", "latitude": "-6.34", "longitude": "108.33", "wilayah_id": "3",
			}
			for field, value := range fields {
				if err := form.WriteField(field, value); err != nil {
					t.Fatal(err)
				}
			}
			photo, err := form.CreateFormFile("foto", "synthetic.png")
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(photo, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
				t.Fatal(err)
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			r := gin.New()
			r.POST("/reports", func(c *gin.Context) {
				c.Set("user_id", uint(7))
				CreateLaporan(c)
			})
			req := httptest.NewRequest(http.MethodPost, "/reports", &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			res := httptest.NewRecorder()
			r.ServeHTTP(res, req)
			if res.Code != tc.wantStatus || cleaned != tc.wantCleanup {
				t.Fatalf("unexpected report response %d, cleanup=%t: %s", res.Code, cleaned, res.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
