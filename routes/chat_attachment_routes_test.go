package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCitizenChatImageRouteRequiresAuthentication(t *testing.T) {
	router := gin.New()
	SetupRoutes(router)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/chat/attachments/9", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("attachment without JWT returned HTTP %d", response.Code)
	}
}
