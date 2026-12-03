package utils

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"backend-jalan-rusak/config"

	"github.com/cloudinary/cloudinary-go/v2"
	"github.com/cloudinary/cloudinary-go/v2/api"
	"github.com/cloudinary/cloudinary-go/v2/api/uploader"
)

func TestPrivateChatCloudinaryValidatesTypeAndCleanupScope(t *testing.T) {
	file := mediaTestImage(t, "synthetic.png")
	provider := mediaMock{
		upload: func(_ context.Context, p uploader.UploadParams) (*uploader.UploadResult, error) {
			if p.Type != api.Authenticated || p.ResourceType != "image" || p.Overwrite == nil || *p.Overwrite {
				t.Fatal("upload did not request authenticated, non-overwriting delivery")
			}
			return &uploader.UploadResult{PublicID: p.PublicID, Type: "authenticated", Format: "png", ResourceType: "image"}, nil
		},
	}
	asset, err := uploadPrivateChatImage(t.Context(), provider, file, 9, "image/png")
	if err != nil || !ownedPrivateChatID(asset.PublicID, 9) {
		t.Fatal("private upload was not scoped to the report")
	}
	deleted := 0
	provider.destroy = func(p uploader.DestroyParams) (*uploader.DestroyResult, error) {
		if p.PublicID != asset.PublicID || p.Type != "authenticated" || p.ResourceType != "image" {
			t.Fatal("cleanup targeted a different asset")
		}
		deleted++
		return &uploader.DestroyResult{Result: "ok"}, nil
	}
	if deletePrivateChatImage(t.Context(), provider, asset.PublicID, 8) == nil || deleted != 0 {
		t.Fatal("cleanup allowed deleting an asset from a different report")
	}
	if deletePrivateChatImage(t.Context(), provider, asset.PublicID, 9) != nil || deleted != 1 {
		t.Fatal("cleanup did not remove the verified private upload")
	}
	provider.upload = func(_ context.Context, p uploader.UploadParams) (*uploader.UploadResult, error) {
		return &uploader.UploadResult{PublicID: p.PublicID, Type: "upload", Format: "png", ResourceType: "image"}, nil
	}
	if result, err := uploadPrivateChatImage(t.Context(), provider, file, 9, "image/png"); err == nil || result.PublicID != "" {
		t.Fatal("a public delivery response was accepted")
	}
}

type privateChatTransportFunc func(*http.Request) (*http.Response, error)

func (fn privateChatTransportFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestPrivateChatCloudinaryReadsOnlySignedAuthenticatedImages(t *testing.T) {
	previousCloud, previousClient := config.Cld, privateChatDeliveryClient
	t.Cleanup(func() { config.Cld, privateChatDeliveryClient = previousCloud, previousClient })
	var err error
	config.Cld, err = cloudinary.NewFromParams("test-roadis", "synthetic-key", "synthetic-secret")
	if err != nil {
		t.Fatal("could not create synthetic Cloudinary config")
	}
	id := "roadis/chat-warga/9/000000000000000000000000000000ab"
	image := []byte("\x89PNG\r\n\x1a\n")
	body := image
	standardPath := regexp.MustCompile(`^/test-roadis/image/authenticated/s--[A-Za-z0-9_-]{8}--/`)
	privateChatDeliveryClient = &http.Client{
		CheckRedirect: previousClient.CheckRedirect,
		Transport: privateChatTransportFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Scheme != "https" || request.URL.Host != "res.cloudinary.com" ||
				!strings.HasPrefix(request.URL.Path, "/test-roadis/image/authenticated/s--") ||
				!strings.HasSuffix(request.URL.Path, "/"+id+".png") {
				t.Fatal("delivery request lacked the signed authenticated route")
			}
			if !standardPath.MatchString(request.URL.Path) {
				return &http.Response{StatusCode: 401, Body: http.NoBody}, nil
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}, nil
		}),
	}
	content, err := ReadPrivateChatImage(t.Context(), id, "png", "image/png", 9)
	if err != nil || !bytes.Equal(image, content) {
		t.Fatal("signed delivery failed for the synthetic image")
	}
	body = []byte("not an image")
	if _, err := ReadPrivateChatImage(t.Context(), id, "png", "image/png", 9); err == nil {
		t.Fatal("provider content which is not an image was served")
	}
	if _, err := ReadPrivateChatImage(t.Context(), id, "png", "image/png", 8); err == nil {
		t.Fatal("delivery accepted a different report's asset")
	}
}

func TestPrivateChatCloudinaryPreservesSafeUpstreamFailures(t *testing.T) {
	previousCloud, previousClient := config.Cld, privateChatDeliveryClient
	t.Cleanup(func() { config.Cld, privateChatDeliveryClient = previousCloud, previousClient })
	cld, err := cloudinary.NewFromParams("test-roadis", "synthetic-key", "synthetic-secret")
	if err != nil {
		t.Fatal("could not create synthetic Cloudinary config")
	}
	config.Cld = cld
	id := "roadis/chat-warga/9/000000000000000000000000000000ab"

	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized, http.StatusServiceUnavailable, http.StatusFound} {
		requests := 0
		privateChatDeliveryClient = &http.Client{
			CheckRedirect: previousClient.CheckRedirect,
			Transport: privateChatTransportFunc(func(*http.Request) (*http.Response, error) {
				requests++
				return &http.Response{
					StatusCode: status,
					Header: http.Header{
						"Location":    []string{"https://example.invalid/should-not-follow"},
						"X-Cld-Error": []string{"synthetic diagnostic that must stay private"},
					},
					Body: http.NoBody,
				}, nil
			}),
		}
		_, err := ReadPrivateChatImage(t.Context(), id, "png", "image/png", 9)
		var upstream PrivateChatUpstreamStatus
		if !errors.As(err, &upstream) || int(upstream) != status || requests != 1 ||
			strings.Contains(err.Error(), "synthetic diagnostic") {
			t.Fatalf("upstream status %d was not reported safely", status)
		}
	}

	privateChatDeliveryClient = &http.Client{Transport: privateChatTransportFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})}
	if _, err := ReadPrivateChatImage(t.Context(), id, "png", "image/png", 9); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("provider timeout lost its error classification")
	}
}
