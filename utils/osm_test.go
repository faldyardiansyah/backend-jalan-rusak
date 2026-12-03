package utils

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func useOSMTestServer(t *testing.T, handler http.Handler, timeout time.Duration) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	origURL, origClient := osmBaseURL, osmHTTPClient
	t.Cleanup(func() {
		osmBaseURL, osmHTTPClient = origURL, origClient
	})
	server.Client().Timeout = timeout
	osmBaseURL, osmHTTPClient = server.URL, server.Client()
}

func useLocalRoadFixture(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.Mkdir("data", 0o755); err != nil {
		t.Fatal(err)
	}
	const road = `{
		"type": "FeatureCollection",
		"features": [{
			"type": "Feature",
			"properties": {"name": "Jalan Uji", "highway": "secondary"},
			"geometry": {"type": "LineString", "coordinates": [[108.3299, -6.34], [108.3301, -6.34]]}
		}]
	}`
	if err := os.WriteFile(filepath.Join("data", "ROADIS_Jalan_Indramayu.geojson"), []byte(road), 0o600); err != nil {
		t.Fatal(err)
	}

	// t.Chdir limits this fixture to serial tests. Reload the dataset after cleanup.
	reset := func() {
		jalanLokalOnce = sync.Once{}
		jalanLokalData, jalanLokalErr = nil, nil
	}
	reset()
	t.Cleanup(reset)
}

func TestReverseGeocodeOSM_Success(t *testing.T) {
	useLocalRoadFixture(t)
	useOSMTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// The external road class deliberately differs from the local GeoJSON.
		_, _ = io.WriteString(w, `{"address":{"village":"Desa Sukaurip"},"extratags":{"highway":"primary"}}`)
	}), time.Second)

	nama, jenisJalan, err := ReverseGeocodeOSM(-6.34, 108.33)
	if err != nil {
		t.Fatalf("expected success, got error: %v", err)
	}
	if nama != "Desa Sukaurip" {
		t.Errorf("expected nama 'Desa Sukaurip', got %q", nama)
	}
	if jenisJalan != "kabupaten" {
		t.Errorf("expected jenisJalan 'kabupaten', got %q", jenisJalan)
	}
}

func TestReverseGeocodeOSM_Timeout(t *testing.T) {
	useLocalRoadFixture(t)
	useOSMTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(300 * time.Millisecond):
			_, _ = io.WriteString(w, `{}`)
		}
	}), 50*time.Millisecond)

	start := time.Now()
	nama, jenisJalan, err := ReverseGeocodeOSM(-6.34, 108.33)
	duration := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected timeout error, got %v", err)
	}
	if duration > 200*time.Millisecond {
		t.Errorf("request took too long (%v), timeout did not trigger properly", duration)
	}
	if nama != "" || jenisJalan != "kabupaten" {
		t.Errorf("expected no region and local road class 'kabupaten', got %q and %q", nama, jenisJalan)
	}
}

func TestReverseGeocodeOSM_Non200(t *testing.T) {
	const upstreamBody = "internal upstream details"
	useOSMTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, upstreamBody)
	}), time.Second)

	_, _, err := ReverseGeocodeOSM(-6.34, 108.33)
	if err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("expected error on HTTP 503, got %v", err)
	}
	if strings.Contains(err.Error(), upstreamBody) {
		t.Error("expected error to omit the upstream body")
	}
}

func TestReverseGeocodeOSM_MalformedJSON(t *testing.T) {
	useOSMTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{ invalid json ]`)
	}), time.Second)

	_, _, err := ReverseGeocodeOSM(-6.34, 108.33)
	var syntaxErr *json.SyntaxError
	if !errors.As(err, &syntaxErr) {
		t.Fatalf("expected decode error on malformed JSON, got %v", err)
	}
}

func TestReverseGeocodeOSM_TrailingJSON(t *testing.T) {
	useOSMTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"address":{"village":"Desa Sukaurip"}} {}`)
	}), time.Second)

	nama, _, err := ReverseGeocodeOSM(-6.34, 108.33)
	var syntaxErr *json.SyntaxError
	if nama != "" || !errors.As(err, &syntaxErr) {
		t.Fatalf("expected trailing JSON to invalidate the response, got region %q, err %v", nama, err)
	}
}

func TestReverseGeocodeOSM_OversizedResponse(t *testing.T) {
	useOSMTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{}`+strings.Repeat(" ", osmMaxResponseBytes))
	}), time.Second)

	_, _, err := ReverseGeocodeOSM(-6.34, 108.33)
	if err == nil || !strings.Contains(err.Error(), "melebihi batas ukuran") {
		t.Fatalf("expected oversized response to be rejected, got %v", err)
	}
}
