package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGoogleLoginRouteRequiresOAuthClientID(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", "")
	router := gin.New()
	SetupRoutes(router)

	request := httptest.NewRequest(http.MethodPost, "/api/auth/google", strings.NewReader(`{"id_token":"test-token"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected Google login to fail closed without a Client ID, got %d", response.Code)
	}
}

func TestGoogleLoginRouteRejectsMissingToken(t *testing.T) {
	router := gin.New()
	SetupRoutes(router)
	request := httptest.NewRequest(http.MethodPost, "/api/auth/google", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `"code":"google_token_required"`) {
		t.Fatalf("expected missing Google ID token to return HTTP 400, got %d", response.Code)
	}
}
