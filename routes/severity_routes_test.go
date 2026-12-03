package routes_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/controllers/admin"
	"backend-jalan-rusak/controllers/warga"
	"backend-jalan-rusak/models"
	"backend-jalan-rusak/routes"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func TestSeverityVerificationWorkflow(t *testing.T) {
	db, err := config.EnsureTestDB()
	if err != nil {
		t.Skipf("isolated MySQL unavailable: %v", err)
	}
	t.Setenv("JWT_SECRET", "roadis-test-severity-workflow")
	gin.SetMode(gin.TestMode)
	router := gin.New()
	routes.SetupRoutes(router)

	suffix := time.Now().UnixNano()
	regionA := models.Wilayah{Nama: fmt.Sprintf("Phase 02A A %d", suffix), Tipe: "desa"}
	regionB := models.Wilayah{Nama: fmt.Sprintf("Phase 02A B %d", suffix), Tipe: "desa"}
	createSeverityFixture(t, db, &regionA)
	createSeverityFixture(t, db, &regionB)
	actor := func(role models.UserRole, region *uint) (models.User, string) {
		user := models.User{
			Name: "Test " + string(role), Email: fmt.Sprintf("severity_%s_%d@example.invalid", role, suffix),
			Password: "fixture", Role: role, WilayahID: region, TokenVersion: 1,
		}
		createSeverityFixture(t, db, &user)
		token, err := utils.GenerateToken(user.ID, user.Email, user.Role, user.WilayahID, user.TokenVersion)
		if err != nil {
			t.Fatal(err)
		}
		return user, token
	}
	citizen, citizenToken := actor(models.RoleWarga, nil)
	pemdes, pemdesToken := actor(models.RoleAdminPemdes, &regionA.ID)
	_, puToken := actor(models.RoleAdminPu, nil)
	super, superToken := actor(models.RoleSuperAdmin, nil)

	oldUploader := warga.LaporanUploader
	warga.LaporanUploader = func(context.Context, *multipart.FileHeader, utils.MediaScope) (string, error) {
		return "https://example.invalid/photo.jpg", nil
	}
	t.Cleanup(func() { warga.LaporanUploader = oldUploader })
	oldTransport := http.DefaultTransport
	http.DefaultTransport = severityTestTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"address":{}}`)),
		}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = oldTransport })

	request := func(method, path, token string, body io.Reader, contentType string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, body)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	load := func(id uint) models.LaporanKerusakan {
		t.Helper()
		var report models.LaporanKerusakan
		if err := db.First(&report, id).Error; err != nil {
			t.Fatal(err)
		}
		return report
	}
	submit := func(fields map[string]string) models.LaporanKerusakan {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		for field, value := range map[string]string{
			"judul": "Jalan rusak", "deskripsi": "Perlu diperiksa", "tipe_kerusakan": "Pilihan warga",
			"latitude": "-6.34", "longitude": "108.33", "wilayah_id": fmt.Sprint(regionA.ID),
		} {
			if err := form.WriteField(field, value); err != nil {
				t.Fatal(err)
			}
		}
		for field, value := range fields {
			if err := form.WriteField(field, value); err != nil {
				t.Fatal(err)
			}
		}
		photo, err := form.CreateFormFile("foto", "photo.jpg")
		if err != nil {
			t.Fatal(err)
		}
		if err := jpeg.Encode(photo, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
			t.Fatal(err)
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		rec := request(http.MethodPost, "/api/warga/laporan", citizenToken, &body, form.FormDataContentType())
		assertSeverityHTTP(t, rec, http.StatusOK)
		data := severityResponseData[warga.LaporanResponse](t, rec)
		t.Cleanup(func() {
			db.Unscoped().Where("laporan_id = ?", data.ID).Delete(&models.Notifikasi{})
			db.Unscoped().Delete(&models.LaporanKerusakan{}, data.ID)
		})
		if data.ID == 0 || data.Severity != nil || data.SeverityVerificationStatus != models.SeverityPending ||
			data.SeverityVerifiedBy != nil || data.SeverityVerifiedAt != nil {
			t.Fatalf("new report response must be pending: %+v", data)
		}
		report := load(data.ID)
		if report.Severity != nil || report.SeverityVerificationStatus != models.SeverityPending {
			t.Fatalf("new report in DB must be pending: %+v", report)
		}
		return report
	}
	assess := func(id uint, token, payload string) *httptest.ResponseRecorder {
		path := fmt.Sprintf("/api/admin/laporan/%d/severity", id)
		return request(http.MethodPut, path, token, strings.NewReader(payload), "application/json")
	}
	history := func(id uint, token string) *httptest.ResponseRecorder {
		return request(http.MethodGet, fmt.Sprintf("/api/admin/laporan/%d/severity-history", id), token, nil, "")
	}

	legacy := submit(map[string]string{
		"ai_model": "yolov11", "ai_confidence": "0.9999", "severity": "berat", "ai_label": "Lubang Jalan",
	})
	if legacy.AISeverityEstimate == nil || *legacy.AISeverityEstimate != "berat" || legacy.AIConfidence == nil ||
		*legacy.AIConfidence != 0.9999 || legacy.AIDamageType == nil || *legacy.AIDamageType != "Lubang Jalan" {
		t.Fatalf("legacy estimate and class label must survive separately: %+v", legacy.ReportAI)
	}
	modern := submit(map[string]string{
		"ai_provider": "yolo", "ai_model": "yolov11", "ai_confidence": "0.45", "ai_confidence_type": "model_score",
		"ai_damage_type": "pothole", "ai_severity_estimate": "sedang", "severity": "berat",
		"ai_detections":       `[{"class_name":"pothole","confidence":0.45}]`,
		"ai_requested_engine": "groq", "ai_fallback_used": "true", "ai_fallback_reason": "timeout",
	})
	if modern.AISeverityEstimate == nil || *modern.AISeverityEstimate != "sedang" ||
		!json.Valid(modern.AIDetections) || modern.AIRequestedEngine == nil || *modern.AIRequestedEngine != "groq" ||
		modern.AIFallbackUsed == nil || !*modern.AIFallbackUsed ||
		modern.AIFallbackReason == nil || *modern.AIFallbackReason != "timeout" ||
		modern.TipeKerusakan != "Pilihan warga" || modern.AIDamageType == nil || *modern.AIDamageType != "pothole" {
		t.Fatalf("modern metadata must survive separately: %+v", modern.ReportAI)
	}
	manual := submit(map[string]string{"severity": "berat"})
	if manual.AISeverityEstimate != nil || manual.AIModel != "" || manual.AIConfidence != nil {
		t.Fatalf("manual report has unexpected AI metadata: %+v", manual.ReportAI)
	}

	// Set known road jurisdictions for the scope checks, independent of the GeoJSON fixture.
	for _, tc := range []struct {
		id     uint
		road   string
		region uint
	}{
		{legacy.ID, "desa", regionA.ID},
		{modern.ID, "desa", regionB.ID},
		{manual.ID, "kabupaten", regionA.ID},
	} {
		if err := db.Model(&models.LaporanKerusakan{}).Where("id = ?", tc.id).Updates(map[string]any{
			"jenis_jalan": tc.road, "wilayah_id": tc.region,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}

	const confirm = `{"decision":"confirm_ai","severity":"ringan","note":""}`
	const correct = `{"decision":"correct_ai","severity":"sedang","note":"Pemeriksaan visual"}`
	const manualDecision = `{"decision":"manual_assessment","severity":"berat","note":"Inspeksi lapangan"}`
	assertSeverityHTTP(t, assess(legacy.ID, "", confirm), http.StatusUnauthorized)
	assertSeverityHTTP(t, assess(legacy.ID, citizenToken, confirm), http.StatusForbidden)
	assertSeverityHTTP(t, assess(modern.ID, pemdesToken, confirm), http.StatusForbidden)
	assertSeverityHTTP(t, assess(legacy.ID, puToken, confirm), http.StatusForbidden)
	assertSeverityHTTP(t, assess(manual.ID, puToken, confirm), http.StatusBadRequest)
	assertSeverityHTTP(t, assess(manual.ID, puToken, correct), http.StatusBadRequest)
	assertSeverityHTTP(t, assess(legacy.ID, pemdesToken, `{"decision":"correct_ai","severity":"sedang","note":" "}`), http.StatusBadRequest)
	assertSeverityHTTP(t, assess(manual.ID, puToken, `{"decision":"manual_assessment","severity":"berat"}`), http.StatusBadRequest)
	assertSeverityHTTP(t, assess(manual.ID, puToken, `{"decision":"manual_assessment","severity":"belum_dinilai","note":"invalid"}`), http.StatusBadRequest)
	assertSeverityHTTP(t, assess(legacy.ID, pemdesToken, `{"severity":"berat"}`), http.StatusBadRequest)
	assertSeverityHTTP(t, history(legacy.ID, ""), http.StatusUnauthorized)
	assertSeverityHTTP(t, history(legacy.ID, citizenToken), http.StatusForbidden)
	assertSeverityHTTP(t, history(modern.ID, pemdesToken), http.StatusNotFound)
	// PU can view severity history for roads outside its verification scope.
	empty := history(legacy.ID, puToken)
	assertSeverityHTTP(t, empty, http.StatusOK)
	if got := severityResponseData[[]models.RiwayatPenilaianSeverity](t, empty); got == nil || len(got) != 0 {
		t.Fatalf("expected an empty history array, got %+v", got)
	}

	confirmed := assess(legacy.ID, pemdesToken, confirm)
	assertSeverityHTTP(t, confirmed, http.StatusOK)
	report := severityResponseData[models.LaporanKerusakan](t, confirmed)
	if report.Severity == nil || *report.Severity != "berat" || report.SeverityVerificationStatus != models.SeverityVerified ||
		report.SeverityVerifiedBy == nil || *report.SeverityVerifiedBy != pemdes.ID || report.SeverityVerifiedAt == nil {
		t.Fatalf("confirm must use stored estimate and return verified report: %+v", report)
	}
	// Confirming the already selected severity must still append an event.
	assertSeverityHTTP(t, assess(legacy.ID, pemdesToken, confirm), http.StatusOK)
	assertSeverityHTTP(t, assess(legacy.ID, pemdesToken, correct), http.StatusOK)
	assertSeverityHTTP(t, assess(manual.ID, puToken, manualDecision), http.StatusOK)
	assertSeverityHTTP(t, assess(modern.ID, superToken, manualDecision), http.StatusOK)

	auditResponse := history(legacy.ID, puToken)
	assertSeverityHTTP(t, auditResponse, http.StatusOK)
	events := severityResponseData[[]models.RiwayatPenilaianSeverity](t, auditResponse)
	if len(events) != 3 || events[0].Decision != "confirm_ai" || events[0].PreviousSeverity != nil ||
		events[0].NewSeverity != "berat" || events[0].AdminID != pemdes.ID || events[0].AdminName != pemdes.Name ||
		events[0].AdminRole != models.RoleAdminPemdes || events[0].VerifiedAt.IsZero() ||
		events[1].PreviousSeverity == nil || *events[1].PreviousSeverity != "berat" || events[1].NewSeverity != "berat" ||
		events[2].Decision != "correct_ai" || events[2].PreviousSeverity == nil || *events[2].PreviousSeverity != "berat" ||
		events[2].NewSeverity != "sedang" || events[2].AISeverityEstimate == nil || *events[2].AISeverityEstimate != "berat" ||
		events[2].Note != "Pemeriksaan visual" || events[0].ID >= events[1].ID || events[1].ID >= events[2].ID {
		t.Fatalf("unexpected verification history: %+v", events)
	}
	for _, target := range []struct {
		id  uint
		est *string
	}{
		{manual.ID, nil},
		{modern.ID, modern.AISeverityEstimate},
	} {
		result := history(target.id, superToken)
		assertSeverityHTTP(t, result, http.StatusOK)
		entries := severityResponseData[[]models.RiwayatPenilaianSeverity](t, result)
		if len(entries) != 1 || entries[0].Decision != "manual_assessment" || entries[0].NewSeverity != "berat" ||
			(entries[0].AISeverityEstimate == nil) != (target.est == nil) {
			t.Fatalf("manual assessment must capture whether an estimate existed: %+v", entries)
		}
	}
	if citizen.ID != legacy.UserID {
		t.Fatalf("report owner must come from the bearer token")
	}

	const callback = "phase02a:fail_severity_audit"
	if err := db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == (models.RiwayatPenilaianSeverity{}).TableName() {
			tx.AddError(errors.New("simulated audit insert failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	failed := assess(legacy.ID, superToken, manualDecision)
	if err := db.Callback().Create().Remove(callback); err != nil {
		t.Fatal(err)
	}
	assertSeverityHTTP(t, failed, http.StatusInternalServerError)
	persisted := load(legacy.ID)
	if persisted.Severity == nil || *persisted.Severity != "sedang" || persisted.SeverityVerifiedBy == nil ||
		*persisted.SeverityVerifiedBy != pemdes.ID || persisted.SeverityVerifiedAt == nil ||
		persisted.SeverityVerifiedAt.UnixMilli() != events[2].VerifiedAt.UnixMilli() {
		t.Fatalf("audit failure must roll back the report update: %+v", persisted)
	}
	afterFailure := history(legacy.ID, superToken)
	assertSeverityHTTP(t, afterFailure, http.StatusOK)
	if got := severityResponseData[[]models.RiwayatPenilaianSeverity](t, afterFailure); len(got) != 3 {
		t.Fatalf("failed verification must not append an event: %+v", got)
	}

	// Concurrent decisions must read the previous value under the same row lock.
	var both sync.WaitGroup
	for _, payload := range []string{manualDecision, `{"decision":"manual_assessment","severity":"ringan","note":"Tinjauan lain"}`} {
		both.Go(func() {
			rec := assess(legacy.ID, superToken, payload)
			if rec.Code != http.StatusOK {
				t.Errorf("concurrent decision returned %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
	both.Wait()
	final := history(legacy.ID, superToken)
	assertSeverityHTTP(t, final, http.StatusOK)
	events = severityResponseData[[]models.RiwayatPenilaianSeverity](t, final)
	if len(events) != 5 || events[3].PreviousSeverity == nil || *events[3].PreviousSeverity != "sedang" ||
		events[4].PreviousSeverity == nil || *events[4].PreviousSeverity != events[3].NewSeverity || events[4].AdminID != super.ID {
		t.Fatalf("concurrent audit events must form a severity chain: %+v", events)
	}

	// Verify while UpdateStatusLaporan is between its initial read and its write.
	oldBuktiUploader := admin.BuktiUploader
	t.Cleanup(func() { admin.BuktiUploader = oldBuktiUploader })
	admin.BuktiUploader = func(context.Context, *multipart.FileHeader, utils.MediaScope) (string, error) {
		rec := assess(legacy.ID, superToken, correct)
		if rec.Code != http.StatusOK {
			return "", fmt.Errorf("concurrent verification returned %d: %s", rec.Code, rec.Body.String())
		}
		return "https://example.invalid/bukti.jpg", nil
	}
	var statusBody bytes.Buffer
	statusForm := multipart.NewWriter(&statusBody)
	if err := statusForm.WriteField("status", "proses"); err != nil {
		t.Fatal(err)
	}
	evidence, err := statusForm.CreateFormFile("foto_bukti", "bukti.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(evidence, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	if err := statusForm.Close(); err != nil {
		t.Fatal(err)
	}
	assertSeverityHTTP(t, request(http.MethodPut, fmt.Sprintf("/api/admin/laporan/%d/status", legacy.ID),
		pemdesToken, &statusBody, statusForm.FormDataContentType()), http.StatusOK)
	persisted = load(legacy.ID)
	if persisted.Status != "proses" || persisted.Severity == nil || *persisted.Severity != "sedang" ||
		persisted.SeverityVerifiedBy == nil || *persisted.SeverityVerifiedBy != super.ID {
		t.Fatalf("status update must preserve the severity decision made during upload: %+v", persisted)
	}
}

type severityTestTransport func(*http.Request) (*http.Response, error)

func (fn severityTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func createSeverityFixture(t *testing.T, db *gorm.DB, value any) {
	t.Helper()
	if err := db.Create(value).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Unscoped().Delete(value) })
}

func assertSeverityHTTP(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("expected HTTP %d, got %d: %s", want, rec.Code, rec.Body.String())
	}
}

func severityResponseData[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var payload struct {
		Data T `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid response body: %v", err)
	}
	return payload.Data
}
