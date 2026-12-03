package services

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	googleIssuer  = "https://accounts.google.com"
	googleKeysURL = "https://www.googleapis.com/oauth2/v3/certs"
)

var (
	ErrGoogleTokenInvalid          = errors.New("invalid Google ID token")
	ErrGoogleEmailNotAuthoritative = errors.New("Google does not manage this email address")
	googleKeys                     = oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}), googleKeysURL)
)

type GoogleIdentity struct {
	Email   string
	Name    string
	Picture string
}

func VerifyGoogleIDToken(ctx context.Context, rawToken, clientID string) (GoogleIdentity, error) {
	return verifyGoogleIDToken(ctx, rawToken, clientID, googleKeys)
}

func verifyGoogleIDToken(ctx context.Context, rawToken, clientID string, keys oidc.KeySet) (GoogleIdentity, error) {
	if clientID == "" {
		return GoogleIdentity{}, ErrGoogleTokenInvalid
	}

	verifier := oidc.NewVerifier(googleIssuer, keys, &oidc.Config{
		ClientID:             clientID,
		SupportedSigningAlgs: []string{oidc.RS256},
	})
	token, err := verifier.Verify(ctx, rawToken)
	if err != nil || len(token.Audience) != 1 || !token.Expiry.After(time.Now()) ||
		strings.TrimSpace(token.Subject) == "" {
		return GoogleIdentity{}, ErrGoogleTokenInvalid
	}

	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		HostedDomain  string `json:"hd"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := token.Claims(&claims); err != nil || !claims.EmailVerified {
		return GoogleIdentity{}, ErrGoogleTokenInvalid
	}

	email := strings.ToLower(strings.TrimSpace(claims.Email))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len([]rune(email)) > 150 {
		return GoogleIdentity{}, ErrGoogleTokenInvalid
	}

	localPart, domain, _ := strings.Cut(email, "@")
	// ROADIS has no provider subject binding. Link by email only when Google
	// is authoritative for it.
	if domain != "gmail.com" && strings.TrimSpace(claims.HostedDomain) == "" {
		return GoogleIdentity{}, ErrGoogleEmailNotAuthoritative
	}

	name := []rune(strings.TrimSpace(claims.Name))
	if len(name) == 0 {
		name = []rune(localPart)
	}
	if len(name) > 150 {
		name = name[:150]
	}

	picture := ""
	if parsed, err := url.Parse(claims.Picture); err == nil && parsed.Scheme == "https" &&
		parsed.Hostname() != "" && parsed.User == nil {
		picture = claims.Picture
	}
	return GoogleIdentity{Email: email, Name: string(name), Picture: picture}, nil
}
