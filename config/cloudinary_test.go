package config

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudinary/cloudinary-go/v2/api/uploader"
)

func TestCloudinaryTransportRejectsHTTPErrorEvenWithSuccessJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("{\"result\":\"ok\"}"))
	}))
	defer server.Close()
	client, err := newCloudinaryClient("mock", "synthetic", "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	client.Upload.Config.API.UploadPrefix = server.URL
	if _, err := client.Upload.Destroy(context.Background(), uploader.DestroyParams{PublicID: "mock-id"}); err == nil ||
		!strings.Contains(err.Error(), "invalid Cloudinary HTTP response") {
		t.Fatal("accepted a non-success HTTP response")
	}
}
