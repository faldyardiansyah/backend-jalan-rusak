package warga

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"backend-jalan-rusak/config"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestWargaMapPublicProjection(t *testing.T) {
	connection, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: connection, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	previous := config.DB
	config.DB = db
	t.Cleanup(func() { config.DB = previous })

	query := `SELECT laporan_kerusakan.id, latitude, longitude, tipe_kerusakan, status, CASE WHEN .* AS severity, jenis_jalan, COALESCE\(wilayah.nama, ''\) AS wilayah_nama FROM .laporan_kerusakan. LEFT JOIN wilayah .* WHERE laporan_kerusakan.deleted_at IS NULL AND laporan_kerusakan.status IN \(\?,\?\)`
	columns := []string{"id", "latitude", "longitude", "tipe_kerusakan", "status", "severity", "jenis_jalan", "wilayah_nama"}
	for _, tc := range []struct {
		name, status string
		userID       uint
		wantMarkers  int
	}{
		{"Warga A without filter", "", 1, 2},
		{"Warga B without filter", "", 2, 2},
		{"public status", "proses", 1, 1},
		{"pending remains private", "menunggu", 1, 0},
		{"rejected remains private", "ditolak", 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := sqlmock.NewRows(columns)
			if tc.wantMarkers >= 1 {
				rows.AddRow(11, -6.32, 108.13, "retak", "proses", "sedang", "desa", "Wilayah A")
			}
			if tc.wantMarkers == 2 {
				rows.AddRow(12, -6.35, 108.16, "private fixture description", "selesai", nil, "kabupaten", "Wilayah B")
			}
			path := "/api/warga/laporan/peta"
			if tc.status != "" {
				mock.ExpectQuery(query+` AND laporan_kerusakan.status = \?`).WithArgs("proses", "selesai", tc.status).WillReturnRows(rows)
				path += "?status=" + tc.status
			} else {
				mock.ExpectQuery(query).WithArgs("proses", "selesai").WillReturnRows(rows)
			}
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, path, nil)
			c.Set("user_id", tc.userID)
			GetAllLaporanPeta(c)

			var result struct{ Data []map[string]any }
			if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &result) != nil || len(result.Data) != tc.wantMarkers {
				t.Fatalf("unexpected public marker response: HTTP %d", recorder.Code)
			}
			for _, row := range result.Data {
				if len(row) != len(columns) {
					t.Fatal("marker exposes an unexpected field")
				}
				for _, field := range columns {
					if _, ok := row[field]; !ok {
						t.Fatalf("marker is missing %s", field)
					}
				}
				if row["id"] == float64(12) && row["tipe_kerusakan"] != "Kerusakan jalan" {
					t.Fatal("free-text damage field reached the public map")
				}
			}
		})
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
