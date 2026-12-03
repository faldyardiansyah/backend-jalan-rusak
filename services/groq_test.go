package services

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"backend-jalan-rusak/utils"
)

const validGroqContent = `{"is_road":true,"class_name":"pothole","severity":"sedang","confidence":0.91,"keterangan":"Ada lubang di jalan."}`

func testJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestGroqRejectsInvalidInput(t *testing.T) {
	photo := testJPEG(t)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("invalid input reached upstream")
	}))
	defer server.Close()

	for _, tc := range []struct {
		name string
		key  string
		file []byte
		want error
	}{
		{"empty key", " ", photo, ErrGroqUnavailable},
		{"empty photo", "mock-key", nil, ErrGroqInvalidPhoto},
		{"invalid photo", "mock-key", []byte("not an image"), ErrGroqUnsupportedPhoto},
		{"incomplete JPEG", "mock-key", photo[:32], ErrGroqInvalidPhoto},
		{"photo over limit", "mock-key", make([]byte, utils.MaxUploadImageSizeBytes+1), ErrGroqPhotoTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := analyzeRoadDamage(t.Context(), tc.file, tc.key, server.URL, server.Client())
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestGroqValidatesResponse(t *testing.T) {
	photo := testJPEG(t)
	for _, tc := range []struct {
		name       string
		status     int
		content    string
		raw        bool
		wantDamage string
		wantRoad   bool
	}{
		{"success", 200, validGroqContent, false, "pothole", true},
		{"road without damage", 200, `{"is_road":true,"class_name":"none","severity":"belum_dinilai","confidence":0,"keterangan":"Jalan utuh."}`, false, "none", true},
		{"not a road", 200, `{"is_road":false,"class_name":"none","severity":"belum_dinilai","confidence":0,"keterangan":"Bukan jalan."}`, false, "none", false},
		{"invalid envelope", 200, "{", true, "", false},
		{"empty envelope", 200, "", true, "", false},
		{"empty choices", 200, "{\"choices\":[]}", true, "", false},
		{"empty completion", 200, "", false, "", false},
		{"invalid content", 200, "{", false, "", false},
		{"missing is_road", 200, strings.Replace(validGroqContent, `"is_road":true,`, "", 1), false, "", false},
		{"null is_road", 200, strings.Replace(validGroqContent, "true", "null", 1), false, "", false},
		{"wrong is_road type", 200, strings.Replace(validGroqContent, "true", `"true"`, 1), false, "", false},
		{"severity outside enum", 200, strings.Replace(validGroqContent, "sedang", "kritis", 1), false, "", false},
		{"confidence below range", 200, strings.Replace(validGroqContent, "0.91", "-0.01", 1), false, "", false},
		{"confidence above range", 200, strings.Replace(validGroqContent, "0.91", "1.01", 1), false, "", false},
		{"upstream error", 429, "private provider error", true, "", false},
		{"server failure", 500, "private provider error", true, "", false},
		{"oversized streaming response", 200, strings.Repeat("x", groqResponseLimit+1), true, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer mock-key" {
					t.Error("unexpected method or authorization header")
				}
				var payload struct {
					Model          string `json:"model"`
					ResponseFormat struct {
						Type string `json:"type"`
					} `json:"response_format"`
					Messages []struct {
						Content []struct {
							Text     string `json:"text"`
							ImageURL struct {
								URL string `json:"url"`
							} `json:"image_url"`
						} `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error("invalid request envelope")
				} else if payload.Model != groqModel || payload.ResponseFormat.Type != "json_object" ||
					len(payload.Messages) != 1 || len(payload.Messages[0].Content) != 2 ||
					payload.Messages[0].Content[0].Text != groqPrompt ||
					payload.Messages[0].Content[1].ImageURL.URL != "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(photo) {
					t.Error("unexpected prompt, model, response format or image")
				}
				w.WriteHeader(tc.status)
				if tc.raw {
					w.(http.Flusher).Flush()
					_, _ = io.WriteString(w, tc.content)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []any{map[string]any{"message": map[string]string{"content": tc.content}}},
				})
			}))
			defer server.Close()
			got, err := analyzeRoadDamage(t.Context(), photo, "mock-key", server.URL, server.Client())
			if tc.wantDamage == "" {
				want := ErrGroqUpstream
				if tc.status == http.StatusTooManyRequests {
					want = ErrGroqRateLimited
				}
				if !errors.Is(err, want) {
					t.Fatalf("got %v, want sanitized upstream error", err)
				}
				return
			}
			if err != nil || got.DamageType != tc.wantDamage || got.IsRoad != tc.wantRoad ||
				got.AIModel != "groq_qwen3.8-27b" || got.Description == "" {
				t.Fatalf("unexpected result: %+v, err=%v", got, err)
			}
			if tc.wantDamage == "pothole" && (got.Confidence != 0.91 || got.Severity != "sedang") {
				t.Fatalf("unexpected confidence/severity: %+v", got)
			}
		})
	}
}

func TestGroqTimeoutAndCancellation(t *testing.T) {
	photo := testJPEG(t)
	entered := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		entered <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()

	client := server.Client()
	client.Timeout = 100 * time.Millisecond
	_, err := analyzeRoadDamage(t.Context(), photo, "mock-key", server.URL, client)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want deadline exceeded", err)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("mock timeout request never reached handler")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cancelled := make(chan error, 1)
	go func() {
		_, err := analyzeRoadDamage(ctx, photo, "mock-key", server.URL, server.Client())
		cancelled <- err
	}()
	select {
	case <-entered:
		cancel()
	case <-ctx.Done():
		t.Fatal("mock cancellation request never reached handler")
	}
	if err := <-cancelled; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want request cancellation", err)
	}
}
