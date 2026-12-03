package utils

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudinary/cloudinary-go/v2/api/uploader"
)

type mediaMock struct {
	upload  func(context.Context, uploader.UploadParams) (*uploader.UploadResult, error)
	destroy func(uploader.DestroyParams) (*uploader.DestroyResult, error)
}

func (m mediaMock) Upload(ctx context.Context, _ interface{}, p uploader.UploadParams) (*uploader.UploadResult, error) {
	return m.upload(ctx, p)
}

func (m mediaMock) Destroy(_ context.Context, p uploader.DestroyParams) (*uploader.DestroyResult, error) {
	return m.destroy(p)
}

func mediaTestImage(t *testing.T, filename string) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("foto", filename)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(part, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := multipart.NewReader(&body, w.Boundary()).ReadForm(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.RemoveAll() })
	return f.File["foto"][0]
}

func TestCloudinaryUploadValidatesProviderResponse(t *testing.T) {
	const base = "https://res.cloudinary.com/test-cloud/image/upload/v123/"
	scope := MediaScope{Purpose: ProfileAvatar, Owner: 17}
	photo := mediaTestImage(t, "synthetic.png")
	for _, tc := range []struct {
		name  string
		alter func(*uploader.UploadResult) error
		want  error
	}{
		{"success", func(*uploader.UploadResult) error { return nil }, nil},
		{"provider error", func(*uploader.UploadResult) error { return errors.New("synthetic private provider details") }, errCloudinaryRequest},
		{"missing URL", func(r *uploader.UploadResult) error { r.SecureURL = ""; return nil }, errCloudinaryResponse},
		{"unexpected host", func(r *uploader.UploadResult) error {
			r.SecureURL = strings.Replace(r.SecureURL, "res.cloudinary.com", "cdn.example.invalid", 1)
			return nil
		}, errCloudinaryResponse},
		{"mismatched ID", func(r *uploader.UploadResult) error { r.PublicID = "unrelated"; return nil }, errCloudinaryResponse},
		{"overwrite result", func(r *uploader.UploadResult) error { r.Overwritten = true; return nil }, errCloudinaryResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var expected string
			m := mediaMock{upload: func(_ context.Context, p uploader.UploadParams) (*uploader.UploadResult, error) {
				if !strings.HasPrefix(p.PublicID, scope.prefix()) || p.Overwrite == nil || *p.Overwrite ||
					p.ResourceType != "image" || p.Type != "upload" {
					t.Fatal("unsafe upload parameters")
				}
				expected = base + p.PublicID + ".png"
				res := &uploader.UploadResult{PublicID: p.PublicID, SecureURL: expected, ResourceType: "image", Type: "upload"}
				return res, tc.alter(res)
			}}
			got, err := uploadCloudinary(t.Context(), m, "test-cloud", photo, scope)
			if !errors.Is(err, tc.want) || (tc.want == nil && got != expected) || (tc.want != nil && got != "") {
				t.Fatalf("unexpected upload outcome: URL present=%t, error=%v", got != "", err)
			}
		})
	}
}

func TestCloudinaryUploadTimeoutAndImageMismatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
	defer cancel()
	scope := MediaScope{Purpose: ReportPhoto, Owner: 5}
	m := mediaMock{upload: func(ctx context.Context, _ uploader.UploadParams) (*uploader.UploadResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	if got, err := uploadCloudinary(ctx, m, "test-cloud", mediaTestImage(t, "photo.png"), scope); got != "" ||
		!errors.Is(err, context.DeadlineExceeded) || CloudinaryUploadStatus(err) != http.StatusGatewayTimeout {
		t.Fatalf("upload timeout was not propagated safely: %v", err)
	}
	var called bool
	m.upload = func(context.Context, uploader.UploadParams) (*uploader.UploadResult, error) {
		called = true
		return nil, nil
	}
	if _, err := uploadCloudinary(t.Context(), m, "test-cloud", mediaTestImage(t, "mislabeled.jpg"), scope); err == nil || called {
		t.Fatal("mismatched image reached provider")
	}
}

func TestCloudinaryDestroyRequiresCanonicalOwnedAsset(t *testing.T) {
	const base = "https://res.cloudinary.com/test-cloud/image/upload/v123/"
	scope := MediaScope{Purpose: RepairEvidence, Owner: 17}
	publicID := scope.prefix() + strings.Repeat("a", 32)
	own := base + publicID + ".jpg"
	calls := 0
	result := "ok"
	m := mediaMock{destroy: func(p uploader.DestroyParams) (*uploader.DestroyResult, error) {
		calls++
		if p.PublicID != publicID || p.Invalidate == nil || !*p.Invalidate ||
			p.ResourceType != "image" || p.Type != "upload" {
			t.Fatal("incorrect destroy target")
		}
		return &uploader.DestroyResult{Result: result}, nil
	}}
	for _, raw := range []string{
		strings.Replace(own, "res.cloudinary.com", "example.invalid", 1),
		strings.Replace(own, "test-cloud", "other-cloud", 1),
		strings.Replace(own, "/17/", "/18/", 1),
		strings.Replace(own, "/repair/", "/avatar/", 1),
		strings.Replace(own, "/upload/v123", "/upload/w_200/v123", 1),
		base + "laporan_jalan/legacy.jpg", own + "?opaque", own + "#fragment",
	} {
		if err := deleteCloudinary(m, "test-cloud", raw, scope); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 0 {
		t.Fatalf("provider received %d out-of-scope requests", calls)
	}
	if err := deleteCloudinary(m, "test-cloud", own, scope); err != nil || calls != 1 {
		t.Fatalf("owned asset was not deleted: %v", err)
	}
	result = "not found"
	if err := deleteCloudinary(m, "test-cloud", own, scope); err != nil || calls != 2 {
		t.Fatalf("already deleted asset should be idempotent: %v", err)
	}
	result = "unexpected"
	if err := deleteCloudinary(m, "test-cloud", own, scope); !errors.Is(err, errCloudinaryResponse) {
		t.Fatalf("unexpected result was accepted: %v", err)
	}
}
