package controllers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/controllers"
	"backend-jalan-rusak/models"
	"backend-jalan-rusak/routes"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func TestAdminInboxSummaries(t *testing.T) {
	f, cleanup := setupChatSecurityFixtures(t)
	defer cleanup()

	replyAt := f.chatDesaA.CreatedAt.Add(time.Hour)
	attachment := "https://example.test/attachment.png"
	latest := models.RiwayatChat{
		Model:              gorm.Model{CreatedAt: f.chatDesaA.CreatedAt},
		LaporanKerusakanID: f.lapDesaA.ID,
		UserID:             f.wargaA.ID,
		Pesan:              "Kabar terbaru dari warga",
		DibalasAt:          &replyAt,
		LampiranBalasanURL: &attachment,
	}
	if err := config.DB.Create(&latest).Error; err != nil {
		t.Fatal(err)
	}
	defer config.DB.Unscoped().Delete(&latest)

	// The legacy inbox counts any stored nonempty reply, including whitespace.
	if err := config.DB.Model(&f.chatKabupaten).Update("balasan", " ").Error; err != nil {
		t.Fatal(err)
	}
	if err := config.DB.Model(&f.chatDesaB).Update("balasan", "Balasan Desa B").Error; err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	routes.SetupRoutes(router)
	for _, tc := range []struct {
		name, token string
		visible     []uint
	}{
		{"Pemdes", f.tokenPemdesA, []uint{f.lapDesaA.ID}},
		{"PU", f.tokenPU, []uint{f.lapKabupaten.ID}},
		{"Superadmin", f.tokenSA, []uint{f.lapDesaA.ID, f.lapDesaB.ID, f.lapKabupaten.ID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/admin/chat", nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", response.Code, response.Body)
			}
			var payload struct{ Data []controllers.AdminInboxItem }
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			items := make(map[uint]controllers.AdminInboxItem)
			for _, item := range payload.Data {
				if _, exists := items[item.LaporanID]; exists {
					t.Fatalf("duplicate inbox row for report %d", item.LaporanID)
				}
				items[item.LaporanID] = item
			}
			for _, reportID := range []uint{f.lapDesaA.ID, f.lapDesaB.ID, f.lapKabupaten.ID, f.lapProvinsi.ID, f.lapDeleted.ID} {
				_, actual := items[reportID]
				var want bool
				for _, visible := range tc.visible {
					want = want || reportID == visible
				}
				if actual != want {
					t.Errorf("report %d: visible %t, want %t", reportID, actual, want)
				}
			}
			if item, ok := items[f.lapDesaA.ID]; ok {
				if item.TotalPesan != 2 || !item.MenungguBalasanAdmin ||
					item.IsiPesanTerakhir != "📎 Lampiran gambar" || item.WaktuPesanTerakhir != utils.FormatTanggalIndo(&replyAt) ||
					item.NamaWarga != f.wargaA.Name || item.NamaWilayah != f.desaA.Nama {
					t.Errorf("unexpected Desa A summary: %+v", item)
				}
			}
			if item, ok := items[f.lapDesaB.ID]; ok &&
				(item.TotalPesan != 1 || item.MenungguBalasanAdmin || item.IsiPesanTerakhir != "Balasan Desa B") {
				t.Errorf("unexpected Desa B summary: %+v", item)
			}
			if item, ok := items[f.lapKabupaten.ID]; ok &&
				(item.TotalPesan != 1 || item.MenungguBalasanAdmin || item.IsiPesanTerakhir != " ") {
				t.Errorf("unexpected Kabupaten summary: %+v", item)
			}
		})
	}
}
