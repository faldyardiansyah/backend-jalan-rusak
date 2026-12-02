package controllers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"
	"backend-jalan-rusak/services"
	"backend-jalan-rusak/utils"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

const (
	fixtureGoogleEmail   = "fixture@gmail.com"
	fixtureGoogleClient  = "roadis-test-client.apps.googleusercontent.com"
	fixtureGoogleToken   = "fixture-id-token"
	googleLookupSQL      = "SELECT .* FROM .user. .*FOR UPDATE"
	googleInsertSQL      = "INSERT INTO .user."
	googleLoginUpdateSQL = "UPDATE .user. SET .last_login_at.=\\?,.updated_at.=\\? WHERE .*"
)

func googleMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	connection, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: connection, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
		NamingStrategy:         schema.NamingStrategy{SingularTable: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return db, mock
}

func fixtureGoogleVerifier(t *testing.T) googleTokenVerifier {
	t.Helper()
	return func(_ context.Context, token, clientID string) (services.GoogleIdentity, error) {
		if clientID != fixtureGoogleClient || token != fixtureGoogleToken {
			t.Fatal("handler did not pass the configured Client ID and submitted ID token")
		}
		return services.GoogleIdentity{Email: fixtureGoogleEmail, Name: "Google Fixture"}, nil
	}
}

func googleRequest(method, path, body string) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c, recorder
}

func expectGoogleLoginQuery(mock sqlmock.Sqlmock, rows *sqlmock.Rows) {
	mock.ExpectQuery(googleLookupSQL).WithArgs(fixtureGoogleEmail, 1).WillReturnRows(rows)
}

func googleUserRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "name", "email", "role", "wilayah_id", "profile_photo", "token_version"})
}

func existingGoogleUser(role models.UserRole) *sqlmock.Rows {
	return googleUserRows().AddRow(42, "Existing User", fixtureGoogleEmail, string(role), 7, "https://example.invalid/old-photo.jpg", 3)
}

func expectGoogleCreate(mock sqlmock.Sqlmock) *sqlmock.ExpectedExec {
	return mock.ExpectExec(googleInsertSQL).WithArgs(
		sqlmock.AnyArg(), sqlmock.AnyArg(), nil, "Google Fixture", fixtureGoogleEmail, sqlmock.AnyArg(),
		"warga", "", nil, nil, sqlmock.AnyArg(), sqlmock.AnyArg(), 1,
	)
}

func assertGoogleSession(t *testing.T, response *httptest.ResponseRecorder, id uint, role models.UserRole, version uint) {
	t.Helper()
	var body struct {
		Token string `json:"token"`
		User  struct {
			ID   uint            `json:"id"`
			Role models.UserRole `json:"role"`
		} `json:"user"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &body) != nil ||
		body.User.ID != id || body.User.Role != role {
		t.Fatalf("expected HTTP 200 with the stored account and role, got status %d", response.Code)
	}
	claims, err := utils.ValidateToken(body.Token)
	if err != nil || claims.UserID != id || claims.Role != role || claims.TokenVersion != version {
		t.Fatal("issued JWT does not match the persisted identity")
	}
}

func TestGoogleLoginCreatesWarga(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", fixtureGoogleClient)
	t.Setenv("JWT_SECRET", "google-login-test-only-secret")
	db, mock := googleMockDB(t)
	mock.ExpectBegin()
	expectGoogleLoginQuery(mock, googleUserRows())
	expectGoogleCreate(mock).WillReturnResult(sqlmock.NewResult(41, 1))
	mock.ExpectCommit()

	c, response := googleRequest(http.MethodPost, "/api/auth/google", `{"id_token":"fixture-id-token"}`)
	googleLogin(c, db, fixtureGoogleVerifier(t), rand.Reader)
	assertGoogleSession(t, response, 41, models.RoleWarga, 1)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGoogleLoginPreservesExistingWargaRole(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", fixtureGoogleClient)
	t.Setenv("JWT_SECRET", "google-login-test-only-secret")
	db, mock := googleMockDB(t)
	mock.ExpectBegin()
	expectGoogleLoginQuery(mock, existingGoogleUser(models.RoleWarga))
	mock.ExpectExec(googleLoginUpdateSQL).WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), 42).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	c, response := googleRequest(http.MethodPost, "/api/auth/google", `{"id_token":"fixture-id-token"}`)
	googleLogin(c, db, fixtureGoogleVerifier(t), rand.Reader)
	assertGoogleSession(t, response, 42, models.RoleWarga, 3)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGoogleLoginRejectsAdminRoles(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", fixtureGoogleClient)
	t.Setenv("JWT_SECRET", "google-login-test-only-secret")
	for _, role := range []models.UserRole{models.RoleAdminPemdes, models.RoleAdminPu, models.RoleSuperAdmin} {
		t.Run(string(role), func(t *testing.T) {
			db, mock := googleMockDB(t)
			mock.ExpectBegin()
			expectGoogleLoginQuery(mock, existingGoogleUser(role))
			mock.ExpectRollback()

			c, response := googleRequest(http.MethodPost, "/api/auth/google", `{"id_token":"fixture-id-token"}`)
			googleLogin(c, db, fixtureGoogleVerifier(t), rand.Reader)
			if response.Code != http.StatusForbidden || strings.Contains(response.Body.String(), `"token":`) {
				t.Fatal("admin Google login must return 403 without issuing a session")
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGoogleLoginRejectsInvalidCredentials(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_CLIENT_ID", fixtureGoogleClient)
	db, mock := googleMockDB(t)
	for _, tc := range []struct {
		err  error
		code string
	}{
		{services.ErrGoogleTokenInvalid, "google_token_invalid"},
		{services.ErrGoogleEmailNotAuthoritative, "google_email_not_authoritative"},
	} {
		c, response := googleRequest(http.MethodPost, "/api/auth/google", `{"id_token":"fixture-id-token"}`)
		googleLogin(c, db, func(context.Context, string, string) (services.GoogleIdentity, error) {
			return services.GoogleIdentity{}, tc.err
		}, rand.Reader)
		if response.Code != http.StatusUnauthorized || strings.Contains(response.Body.String(), fixtureGoogleToken) ||
			strings.Contains(response.Body.String(), `"token":`) {
			t.Fatal("failed verification must return 401 without exposing the submitted token or issuing a session")
		}
		var body struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Code != tc.code {
			t.Fatalf("expected safe error code %q for rejected verification", tc.code)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGoogleLoginDoesNotIssueTokenWhenPersistenceFails(t *testing.T) {
	dbErr := errors.New("fixture database error")
	for _, stage := range []string{"begin", "lookup", "create", "update", "no rows", "commit", "entropy", "signing"} {
		t.Run(stage, func(t *testing.T) {
			t.Setenv("GOOGLE_OAUTH_CLIENT_ID", fixtureGoogleClient)
			t.Setenv("JWT_SECRET", "google-login-test-only-secret")
			db, mock := googleMockDB(t)
			var entropy io.Reader = rand.Reader
			switch stage {
			case "begin":
				mock.ExpectBegin().WillReturnError(dbErr)
			case "lookup":
				mock.ExpectBegin()
				mock.ExpectQuery(googleLookupSQL).WithArgs(fixtureGoogleEmail, 1).WillReturnError(dbErr)
				mock.ExpectRollback()
			case "create", "entropy":
				mock.ExpectBegin()
				expectGoogleLoginQuery(mock, googleUserRows())
				if stage == "create" {
					expectGoogleCreate(mock).WillReturnError(dbErr)
				} else {
					entropy = bytes.NewReader(nil)
				}
				mock.ExpectRollback()
			default:
				mock.ExpectBegin()
				expectGoogleLoginQuery(mock, existingGoogleUser(models.RoleWarga))
				update := mock.ExpectExec(googleLoginUpdateSQL).WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), 42)
				switch stage {
				case "update":
					update.WillReturnError(dbErr)
					mock.ExpectRollback()
				case "no rows":
					update.WillReturnResult(sqlmock.NewResult(0, 0))
					mock.ExpectRollback()
				case "commit":
					update.WillReturnResult(sqlmock.NewResult(0, 1))
					mock.ExpectCommit().WillReturnError(dbErr)
				case "signing":
					update.WillReturnResult(sqlmock.NewResult(0, 1))
					t.Setenv("JWT_SECRET", "")
					mock.ExpectRollback()
				}
			}

			c, response := googleRequest(http.MethodPost, "/api/auth/google", `{"id_token":"fixture-id-token"}`)
			googleLogin(c, db, fixtureGoogleVerifier(t), entropy)
			if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), `"token":`) ||
				strings.Contains(response.Body.String(), dbErr.Error()) {
				t.Fatal("failed authentication transaction must not expose DB errors or return a session")
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEmailPasswordLoginStillIssuesSession(t *testing.T) {
	t.Setenv("JWT_SECRET", "google-login-test-only-secret")
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []models.UserRole{models.RoleWarga, models.RoleAdminPemdes, models.RoleAdminPu, models.RoleSuperAdmin} {
		t.Run(string(role), func(t *testing.T) {
			db, mock := googleMockDB(t)
			previous := config.DB
			config.DB = db
			t.Cleanup(func() { config.DB = previous })
			mock.ExpectQuery("SELECT .* FROM .user.").WithArgs(fixtureGoogleEmail, 1).WillReturnRows(
				sqlmock.NewRows([]string{"id", "name", "email", "password", "role", "token_version"}).
					AddRow(17, "Existing User", fixtureGoogleEmail, string(hash), string(role), 2),
			)
			mock.ExpectExec(googleLoginUpdateSQL).WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
				WillReturnResult(sqlmock.NewResult(0, 1))

			c, response := googleRequest(http.MethodPost, "/api/login", `{"email":"fixture@gmail.com","password":"fixture-password"}`)
			Login(c)
			assertGoogleSession(t, response, 17, role, 2)
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
