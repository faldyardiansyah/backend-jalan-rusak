package utils

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"backend-jalan-rusak/config"

	"github.com/cloudinary/cloudinary-go/v2/api"
	"github.com/cloudinary/cloudinary-go/v2/api/uploader"
)

const MaxUploadImageSizeBytes = 5 * 1024 * 1024
const cloudinaryTimeout = 30 * time.Second

var imageMIMEByExtension = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".webp": "image/webp",
}

// ValidateImageFile checks size and that the filename and sniffed content agree.
func ValidateImageFile(fileHeader *multipart.FileHeader, maxSizeBytes ...int64) error {
	if fileHeader == nil {
		return errors.New("File tidak ditemukan")
	}
	maxSize := int64(MaxUploadImageSizeBytes)
	if len(maxSizeBytes) > 0 && maxSizeBytes[0] > 0 {
		maxSize = maxSizeBytes[0]
	}
	if fileHeader.Size <= 0 {
		return errors.New("File tidak boleh kosong")
	}
	if fileHeader.Size > maxSize {
		return fmt.Errorf("Ukuran file melebihi batas maksimal (%d MB)", maxSize/(1024*1024))
	}
	mime := imageMIMEByExtension[strings.ToLower(filepath.Ext(fileHeader.Filename))]
	if mime == "" {
		return errors.New("Ekstensi file tidak didukung. Format yang diizinkan: JPG, PNG, WEBP")
	}
	file, err := fileHeader.Open()
	if err != nil {
		return errors.New("Gagal membaca file")
	}
	defer file.Close()

	var buffer [512]byte
	n, err := io.ReadFull(file, buffer[:])
	if n == 0 || (err != nil && err != io.ErrUnexpectedEOF) {
		return errors.New("Gagal membaca konten file")
	}
	if http.DetectContentType(buffer[:n]) != mime {
		return errors.New("Tipe file tidak valid atau tidak sesuai dengan ekstensi gambar")
	}
	return nil
}

type MediaPurpose string

const (
	ReportPhoto         MediaPurpose = "report"
	ProfileAvatar       MediaPurpose = "avatar"
	RepairEvidence      MediaPurpose = "repair"
	AdminChatAttachment MediaPurpose = "chat"
)

// MediaScope identifies the record owner. Reports use the submitting user until the new report has an ID.
type MediaScope struct {
	Purpose MediaPurpose
	Owner   uint
}

func (scope MediaScope) prefix() string {
	return "roadis/" + string(scope.Purpose) + "/" + strconv.FormatUint(uint64(scope.Owner), 10) + "/"
}

type cloudinaryUploader interface {
	Upload(context.Context, interface{}, uploader.UploadParams) (*uploader.UploadResult, error)
	Destroy(context.Context, uploader.DestroyParams) (*uploader.DestroyResult, error)
}

var (
	errCloudinaryUnavailable = errors.New("storage foto tidak tersedia")
	errCloudinaryRequest     = errors.New("permintaan storage foto gagal")
	errCloudinaryResponse    = errors.New("respons storage foto tidak valid")
	cloudinaryAssetID        = regexp.MustCompile("^[0-9a-f]{32}$")
	cloudinaryVersion        = regexp.MustCompile("^v[0-9]+$")
)

func useLocalMediaStorage() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("MEDIA_STORAGE")), "local")
}

// LocalMediaDir returns the directory where local uploaded media files are stored.
func LocalMediaDir() string {
	dir := strings.TrimSpace(os.Getenv("LOCAL_MEDIA_DIR"))
	if dir == "" {
		return "./uploads"
	}
	return filepath.Clean(dir)
}

func localMediaBaseURL() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("LOCAL_MEDIA_BASE_URL")), "/")
}

func uploadLocalMedia(header *multipart.FileHeader, scope MediaScope) (string, error) {
	if err := ValidateImageFile(header); err != nil {
		return "", err
	}
	baseURL := localMediaBaseURL()
	if scope.Owner == 0 || baseURL == "" {
		return "", errCloudinaryUnavailable
	}
	file, err := header.Open()
	if err != nil {
		return "", errCloudinaryRequest
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, MaxUploadImageSizeBytes+1))
	if err != nil || int64(len(data)) > MaxUploadImageSizeBytes {
		return "", errCloudinaryRequest
	}

	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", errCloudinaryRequest
	}
	ext := strings.ToLower(filepath.Ext(header.Filename))
	if imageMIMEByExtension[ext] == "" {
		return "", errCloudinaryRequest
	}
	relPath := scope.prefix() + hex.EncodeToString(id[:]) + ext
	targetPath := filepath.Join(LocalMediaDir(), filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return "", errCloudinaryRequest
	}
	if err := os.WriteFile(targetPath, data, 0o644); err != nil {
		return "", errCloudinaryRequest
	}
	return baseURL + "/uploads/" + relPath, nil
}

func deleteLocalMedia(fileURL string, scope MediaScope) error {
	baseURL := localMediaBaseURL()
	if scope.Owner == 0 || baseURL == "" {
		return nil
	}
	prefix := baseURL + "/uploads/" + scope.prefix()
	rest, ok := strings.CutPrefix(fileURL, prefix)
	if !ok {
		return nil
	}
	ext := filepath.Ext(rest)
	id := strings.TrimSuffix(rest, ext)
	if !cloudinaryAssetID.MatchString(id) || imageMIMEByExtension[ext] == "" {
		return nil
	}
	targetPath := filepath.Join(LocalMediaDir(), filepath.FromSlash(scope.prefix()+rest))
	if err := os.Remove(targetPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errCloudinaryRequest
	}
	return nil
}

func UploadCloudinary(ctx context.Context, file *multipart.FileHeader, scope MediaScope) (string, error) {
	if useLocalMediaStorage() {
		return uploadLocalMedia(file, scope)
	}
	if config.Cld == nil {
		return "", errCloudinaryUnavailable
	}
	return uploadCloudinary(ctx, &config.Cld.Upload, config.Cld.Config.Cloud.CloudName, file, scope)
}

func uploadCloudinary(ctx context.Context, client cloudinaryUploader, cloud string, header *multipart.FileHeader, scope MediaScope) (string, error) {
	if err := ValidateImageFile(header); err != nil {
		return "", err
	}
	if scope.Owner == 0 {
		return "", errCloudinaryRequest
	}
	file, err := header.Open()
	if err != nil {
		return "", errCloudinaryRequest
	}
	defer file.Close()

	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", errCloudinaryRequest
	}
	publicID := scope.prefix() + hex.EncodeToString(id[:])
	ctx, cancel := context.WithTimeout(ctx, cloudinaryTimeout)
	defer cancel()
	overwrite := false
	discardFilename := true
	response, err := client.Upload(ctx, file, uploader.UploadParams{
		PublicID: publicID, ResourceType: "image", Type: "upload",
		Overwrite: &overwrite, DiscardOriginalFilename: &discardFilename,
		AllowedFormats: api.CldAPIArray{"jpg", "jpeg", "png", "webp"},
	})
	if err != nil {
		log.Printf("[ROADIS CLOUDINARY] upload error: %v", err)
		return "", safeCloudinaryError(err)
	}
	if response == nil || response.Error.Message != "" || response.PublicID != publicID ||
		response.ResourceType != "image" || response.Type != "upload" || response.Overwritten ||
		ownedCloudinaryID(response.SecureURL, cloud, scope) != publicID {
		if response != nil && response.Error.Message != "" {
			log.Printf("[ROADIS CLOUDINARY] response error: %s", response.Error.Message)
		}
		return "", errCloudinaryResponse
	}
	return response.SecureURL, nil
}

// DeleteCloudinary leaves legacy, external and other owners' URLs intact.
func DeleteCloudinary(fileURL string, scope MediaScope) error {
	if useLocalMediaStorage() {
		return deleteLocalMedia(fileURL, scope)
	}
	if config.Cld == nil {
		return errCloudinaryUnavailable
	}
	return deleteCloudinary(&config.Cld.Upload, config.Cld.Config.Cloud.CloudName, fileURL, scope)
}

func deleteCloudinary(client cloudinaryUploader, cloud, fileURL string, scope MediaScope) error {
	publicID := ownedCloudinaryID(fileURL, cloud, scope)
	if publicID == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), cloudinaryTimeout)
	defer cancel()
	invalidate := true
	response, err := client.Destroy(ctx, uploader.DestroyParams{
		PublicID: publicID, Type: "upload", ResourceType: "image", Invalidate: &invalidate,
	})
	if err != nil {
		return safeCloudinaryError(err)
	}
	if response == nil || response.Error.Message != "" ||
		(response.Result != "ok" && response.Result != "not found") {
		return errCloudinaryResponse
	}
	return nil
}

func ownedCloudinaryID(raw, cloud string, scope MediaScope) string {
	if scope.Owner == 0 || cloud == "" || len(raw) > 255 {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "res.cloudinary.com" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery ||
		parsed.Fragment != "" || parsed.RawPath != "" {
		return ""
	}
	path, ok := strings.CutPrefix(parsed.Path, "/"+cloud+"/image/upload/")
	if !ok {
		return ""
	}
	version, object, ok := strings.Cut(path, "/")
	if !ok || !cloudinaryVersion.MatchString(version) {
		return ""
	}
	extension := filepath.Ext(object)
	publicID := strings.TrimSuffix(object, extension)
	id, ok := strings.CutPrefix(publicID, scope.prefix())
	if !ok || !cloudinaryAssetID.MatchString(id) || imageMIMEByExtension[extension] == "" {
		return ""
	}
	return publicID
}

func safeCloudinaryError(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		return context.Canceled
	default:
		return errCloudinaryRequest
	}
}

func CloudinaryUploadStatus(err error) int {
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	return http.StatusInternalServerError
}
