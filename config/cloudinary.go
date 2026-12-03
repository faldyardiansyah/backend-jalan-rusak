package config

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"regexp"

	"github.com/cloudinary/cloudinary-go/v2"
	"github.com/cloudinary/cloudinary-go/v2/logger"
)

var cloudinaryName = regexp.MustCompile("^[a-z0-9_-]+$")

func newCloudinaryClient(cloud, key, secret string) (*cloudinary.Cloudinary, error) {
	cld, err := cloudinary.NewFromParams(cloud, key, secret)
	if err != nil {
		return nil, err
	}
	cld.Logger.SetLevel(logger.NONE)
	cld.Upload.Client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	cld.Upload.Client.Transport = cloudinaryTransport{http.DefaultTransport}
	return cld, nil
}

type cloudinaryTransport struct{ http.RoundTripper }

func (t cloudinaryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	const responseLimit = 1 << 20
	res, err := t.RoundTripper.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 || res.ContentLength > responseLimit {
		return nil, errors.New("invalid Cloudinary HTTP response")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, responseLimit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > responseLimit {
		return nil, errors.New("Cloudinary response exceeds size limit")
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	res.ContentLength = int64(len(body))
	return res, nil
}
