package services

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
)

func TestVerifyGoogleIDToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keys := &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}
	const clientID = "roadis-test-client.apps.googleusercontent.com"
	baseClaims := jwt.MapClaims{
		"iss": googleIssuer, "aud": clientID, "exp": time.Now().Add(time.Hour).Unix(),
		"sub": "test-google-subject", "email": "Fixture@Gmail.com", "email_verified": true,
	}

	for _, tc := range []struct {
		name        string
		override    jwt.MapClaims
		exclude     string
		wrongKey    bool
		malformed   bool
		expectedErr error
	}{
		{name: "valid"},
		{name: "Google issuer alias", override: jwt.MapClaims{"iss": "accounts.google.com"}},
		{name: "Google Workspace", override: jwt.MapClaims{"email": "fixture@example.org", "hd": "example.org"}},
		{name: "malformed", malformed: true, expectedErr: ErrGoogleTokenInvalid},
		{name: "invalid signature", wrongKey: true, expectedErr: ErrGoogleTokenInvalid},
		{name: "wrong audience", override: jwt.MapClaims{"aud": "another-client"}, expectedErr: ErrGoogleTokenInvalid},
		{name: "multiple audiences", override: jwt.MapClaims{"aud": []string{clientID, "another-client"}}, expectedErr: ErrGoogleTokenInvalid},
		{name: "wrong issuer", override: jwt.MapClaims{"iss": "https://issuer.example.invalid"}, expectedErr: ErrGoogleTokenInvalid},
		{name: "Firebase token", override: jwt.MapClaims{"iss": "https://securetoken.google.com/roadismobile"}, expectedErr: ErrGoogleTokenInvalid},
		{name: "expired", override: jwt.MapClaims{"exp": time.Now().Add(-time.Hour).Unix()}, expectedErr: ErrGoogleTokenInvalid},
		{name: "missing expiration", exclude: "exp", expectedErr: ErrGoogleTokenInvalid},
		{name: "unverified email", override: jwt.MapClaims{"email_verified": false}, expectedErr: ErrGoogleTokenInvalid},
		{name: "missing email verification", exclude: "email_verified", expectedErr: ErrGoogleTokenInvalid},
		{name: "empty subject", override: jwt.MapClaims{"sub": " "}, expectedErr: ErrGoogleTokenInvalid},
		{name: "non Google managed address", override: jwt.MapClaims{"email": "fixture@example.org"}, expectedErr: ErrGoogleEmailNotAuthoritative},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := "not-a-jwt"
			if !tc.malformed {
				claims := maps.Clone(baseClaims)
				maps.Copy(claims, tc.override)
				delete(claims, tc.exclude)
				signingKey := key
				if tc.wrongKey {
					signingKey = otherKey
				}
				var err error
				raw, err = jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(signingKey)
				if err != nil {
					t.Fatal("could not sign test token")
				}
			}

			identity, err := verifyGoogleIDToken(t.Context(), raw, clientID, keys)
			if !errors.Is(err, tc.expectedErr) {
				t.Fatalf("expected verification error %v, got %v", tc.expectedErr, err)
			}
			if tc.expectedErr == nil && identity.Name != "fixture" {
				t.Fatalf("expected profile name to default to the normalized email local part")
			}
		})
	}
}
