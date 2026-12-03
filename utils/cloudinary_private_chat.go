package utils

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"backend-jalan-rusak/config"

	"github.com/cloudinary/cloudinary-go/v2/api"
	"github.com/cloudinary/cloudinary-go/v2/api/uploader"
)

const citizenChatMedia MediaPurpose = "chat-warga"

var cloudinarySignedPath = regexp.MustCompile(`^s--[A-Za-z0-9_-]{8}--/`)

var privateChatDeliveryClient = &http.Client{
	Timeout: cloudinaryTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type PrivateChatAsset struct {
	PublicID string
	Format   string
}

// PrivateChatUpstreamStatus contains only the provider's HTTP status code.
type PrivateChatUpstreamStatus int

func (status PrivateChatUpstreamStatus) Error() string {
	return fmt.Sprintf("Cloudinary authenticated delivery returned HTTP %d", status)
}

func UploadPrivateChatImage(ctx context.Context, header *multipart.FileHeader, reportID uint, mimeType string) (PrivateChatAsset, error) {
	if config.Cld == nil || config.Cld.Config.Cloud.APISecret == "" {
		return PrivateChatAsset{}, errCloudinaryUnavailable
	}
	return uploadPrivateChatImage(ctx, &config.Cld.Upload, header, reportID, mimeType)
}

func uploadPrivateChatImage(ctx context.Context, client cloudinaryUploader, header *multipart.FileHeader, reportID uint, mimeType string) (PrivateChatAsset, error) {
	if reportID == 0 {
		return PrivateChatAsset{}, errCloudinaryRequest
	}
	file, err := header.Open()
	if err != nil {
		return PrivateChatAsset{}, errCloudinaryRequest
	}
	defer file.Close()

	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return PrivateChatAsset{}, errCloudinaryRequest
	}
	scope := MediaScope{Purpose: citizenChatMedia, Owner: reportID}
	publicID := scope.prefix() + hex.EncodeToString(id[:])
	ctx, cancel := context.WithTimeout(ctx, cloudinaryTimeout)
	defer cancel()
	overwrite := false
	discardFilename := true
	result, err := client.Upload(ctx, file, uploader.UploadParams{
		PublicID: publicID, ResourceType: "image", Type: api.Authenticated,
		Overwrite: &overwrite, DiscardOriginalFilename: &discardFilename,
		AllowedFormats: api.CldAPIArray{"jpg", "jpeg", "png", "webp"},
	})
	if err != nil {
		return PrivateChatAsset{}, safeCloudinaryError(err)
	}
	if result == nil || result.Error.Message != "" || result.PublicID != publicID ||
		result.Type != string(api.Authenticated) || result.ResourceType != "image" ||
		result.Overwritten || imageMIMEByExtension["."+result.Format] != mimeType || mimeType == "" {
		return PrivateChatAsset{}, errCloudinaryResponse
	}
	return PrivateChatAsset{PublicID: publicID, Format: result.Format}, nil
}

func ownedPrivateChatID(publicID string, reportID uint) bool {
	scope := MediaScope{Purpose: citizenChatMedia, Owner: reportID}
	id, ok := strings.CutPrefix(publicID, scope.prefix())
	return reportID != 0 && ok && cloudinaryAssetID.MatchString(id)
}

func DeletePrivateChatImage(ctx context.Context, publicID string, reportID uint) error {
	if config.Cld == nil {
		return errCloudinaryUnavailable
	}
	return deletePrivateChatImage(ctx, &config.Cld.Upload, publicID, reportID)
}

func deletePrivateChatImage(ctx context.Context, client cloudinaryUploader, publicID string, reportID uint) error {
	if !ownedPrivateChatID(publicID, reportID) {
		return errCloudinaryRequest
	}
	invalidate := true
	result, err := client.Destroy(ctx, uploader.DestroyParams{
		PublicID: publicID, Type: string(api.Authenticated), ResourceType: "image", Invalidate: &invalidate,
	})
	if err != nil {
		return safeCloudinaryError(err)
	}
	if result == nil || result.Error.Message != "" || (result.Result != "ok" && result.Result != "not found") {
		return errCloudinaryResponse
	}
	return nil
}

// The signed provider URL is used only by the backend. Clients go through chat authorization.
func privateChatDeliveryURL(publicID, format string, reportID uint) (string, error) {
	if config.Cld == nil || config.Cld.Config.Cloud.APISecret == "" {
		return "", errCloudinaryUnavailable
	}
	if !ownedPrivateChatID(publicID, reportID) || imageMIMEByExtension["."+format] == "" {
		return "", errCloudinaryRequest
	}
	image, err := config.Cld.Image(publicID + "." + format)
	if err != nil {
		return "", errCloudinaryResponse
	}
	image.DeliveryType = api.Authenticated
	image.Config.URL.SignURL = true
	// Authenticated delivery for these originals accepts the standard signature.
	image.Config.URL.LongURLSignature = false
	image.Config.URL.Secure = true
	image.Config.URL.Analytics = false
	raw, err := image.String()
	if err != nil {
		return "", errCloudinaryResponse
	}
	delivery, err := url.Parse(raw)
	if err != nil || delivery.Scheme != "https" || delivery.Host != "res.cloudinary.com" ||
		delivery.User != nil || delivery.RawQuery != "" || delivery.Fragment != "" {
		return "", errCloudinaryResponse
	}
	prefix := "/" + config.Cld.Config.Cloud.CloudName + "/image/authenticated/"
	remainder, matched := strings.CutPrefix(delivery.Path, prefix)
	if !matched || !cloudinarySignedPath.MatchString(remainder) {
		return "", errCloudinaryResponse
	}
	return raw, nil
}

func ReadPrivateChatImage(ctx context.Context, publicID, format, mimeType string, reportID uint) ([]byte, error) {
	signedURL, err := privateChatDeliveryURL(publicID, format, reportID)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, signedURL, nil)
	if err != nil {
		return nil, errCloudinaryRequest
	}
	response, err := privateChatDeliveryClient.Do(request)
	if err != nil {
		return nil, privateChatTransportError(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, PrivateChatUpstreamStatus(response.StatusCode)
	}
	if response.ContentLength > MaxUploadImageSizeBytes {
		return nil, errCloudinaryResponse
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, MaxUploadImageSizeBytes+1))
	if err != nil {
		return nil, privateChatTransportError(err)
	}
	if len(content) == 0 || len(content) > MaxUploadImageSizeBytes ||
		imageMIMEByExtension["."+format] != mimeType || http.DetectContentType(content) != mimeType {
		return nil, errCloudinaryResponse
	}
	return content, nil
}

func privateChatTransportError(err error) error {
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return context.DeadlineExceeded
	}
	return safeCloudinaryError(err)
}
