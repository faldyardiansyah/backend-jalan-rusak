package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/controllers"
	"backend-jalan-rusak/models"
	"backend-jalan-rusak/utils"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

func TestAdminPemdesInboxUsesBothChatMigrations(t *testing.T) {
	t.Setenv("JWT_SECRET", "synthetic-pemdes-inbox-key")
	const adminID, regionID = 4, 5
	token, err := utils.GenerateToken(adminID, "pemdes@example.invalid", models.RoleAdminPemdes, nil)
	if err != nil {
		t.Fatal("could not sign synthetic token")
	}
	router := gin.New()
	SetupRoutes(router)

	for _, tc := range []struct {
		name, missingTable string
		wantStatus         int
	}{
		{name: "both migrations applied", wantStatus: http.StatusOK},
		{name: "reply table missing", missingTable: "riwayat_chat_balasan", wantStatus: http.StatusInternalServerError},
		{name: "citizen attachment table missing", missingTable: "riwayat_chat_lampiran_warga", wantStatus: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			connection, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer connection.Close()
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: connection, SkipInitializeWithVersion: true}), &gorm.Config{
				DisableAutomaticPing: true,
				NamingStrategy:       schema.NamingStrategy{SingularTable: true},
				Logger:               logger.Default.LogMode(logger.Silent),
			})
			if err != nil {
				t.Fatal(err)
			}
			previous := config.DB
			config.DB = db
			defer func() { config.DB = previous }()

			for range 2 {
				mock.ExpectQuery("SELECT .* FROM `user` WHERE .*").WithArgs(adminID, 1).
					WillReturnRows(sqlmock.NewRows([]string{"id", "role", "wilayah_id", "token_version"}).
						AddRow(adminID, models.RoleAdminPemdes, regionID, 1))
			}
			query := mock.ExpectQuery(`(?s)SELECT .*FROM riwayat_chat_balasan WHERE chat_id = riwayat_chat.id.*`+
				`laporan_kerusakan.wilayah_id = \? AND laporan_kerusakan.jenis_jalan = \?.*`+
				`LEFT JOIN riwayat_chat_lampiran_warga AS last_image.*LEFT JOIN riwayat_chat_balasan AS last_reply`).
				WithArgs(regionID, "desa", 1, 1)
			if tc.missingTable == "" {
				now := time.Now()
				query.WillReturnRows(sqlmock.NewRows([]string{"laporan_id", "wilayah_id", "total_pesan",
					"jumlah_pesan_menunggu_balasan", "pesan", "created_at", "reply_text", "reply_at"}).
					AddRow(41, regionID, 2, 1, "Lampiran gambar", now, "Balasan lama", now.Add(-time.Hour)).
					AddRow(42, regionID, 1, 0, "Pesan lama", now, "Balasan terbaru", now.Add(time.Hour)))
			} else {
				query.WillReturnError(&mysqlDriver.MySQLError{Number: 1146, Message: "synthetic schema missing " + tc.missingTable})
			}

			req := httptest.NewRequest(http.MethodGet, "/api/admin/chat?wilayah_id=99", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
			if response.Code != tc.wantStatus || strings.Contains(response.Body.String(), "synthetic schema missing") {
				t.Fatalf("wanted safe HTTP %d, got %d", tc.wantStatus, response.Code)
			}
			if tc.wantStatus == http.StatusOK {
				var body struct{ Data []controllers.AdminInboxItem }
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if len(body.Data) != 2 || body.Data[0].LaporanID != 41 || body.Data[0].TotalPesan != 2 ||
					!body.Data[0].MenungguBalasanAdmin || body.Data[0].JumlahPesanMenungguBalasan != 1 || body.Data[0].IsiPesanTerakhir != "Lampiran gambar" ||
					body.Data[1].LaporanID != 42 || body.Data[1].MenungguBalasanAdmin ||
					body.Data[1].IsiPesanTerakhir != "Balasan terbaru" {
					t.Fatal("unexpected inbox summaries")
				}
			}
		})
	}
}
