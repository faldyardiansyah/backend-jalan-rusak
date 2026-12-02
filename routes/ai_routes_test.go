package routes_test

import (
	"bytes"
	"image"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend-jalan-rusak/models"
	"backend-jalan-rusak/routes"
	"backend-jalan-rusak/utils"

	"github.com/gin-gonic/gin"
)

func TestGroqCitizenRoute(t *testing.T) {
	t.Setenv("JWT_SECRET", "roadis-test-only")
	t.Setenv("GROQ_API_KEY", "")
	gin.SetMode(gin.TestMode)
	router := gin.New()
	routes.SetupRoutes(router)

	citizen, err := utils.GenerateToken(1, "warga@example.invalid", models.RoleWarga, nil)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := utils.GenerateToken(2, "admin@example.invalid", models.RoleAdminPu, nil)
	if err != nil {
		t.Fatal(err)
	}
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, token, field string
		body               []byte
		want               int
	}{
		{"no JWT", "", "foto", photo.Bytes(), http.StatusUnauthorized},
		{"other role", admin, "foto", photo.Bytes(), http.StatusForbidden},
		{"missing foto", citizen, "", nil, http.StatusBadRequest},
		{"empty foto", citizen, "foto", nil, http.StatusBadRequest},
		{"invalid bytes", citizen, "foto", []byte("spoofed JPEG"), http.StatusBadRequest},
		{"file limit", citizen, "foto", make([]byte, utils.MaxUploadImageSizeBytes+1), http.StatusRequestEntityTooLarge},
		{"body limit", citizen, "foto", make([]byte, utils.MaxUploadImageSizeBytes+128*1024), http.StatusRequestEntityTooLarge},
		{"unconfigured provider", citizen, "foto", photo.Bytes(), http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			if tc.field != "" {
				part, err := writer.CreateFormFile(tc.field, "foto.jpg")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := part.Write(tc.body); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/warga/ai/analyze", &body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != tc.want {
				t.Fatalf("got %d, want %d; response=%s", response.Code, tc.want, response.Body)
			}
			if strings.Contains(response.Body.String(), "GROQ_API_KEY") {
				t.Fatal("response exposes internal configuration")
			}
		})
	}
}
