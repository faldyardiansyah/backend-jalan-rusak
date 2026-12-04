package seeders

import (
	"bytes"
	"crypto/rand"
	"errors"
	"log"
	"os"
	"strings"
	"testing"

	"backend-jalan-rusak/models"

	"github.com/DATA-DOG/go-sqlmock"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

const seedWilayahLookup = `SELECT .* FROM .wilayah. WHERE .*nama = `

func newSeederMock(t *testing.T, sqlLogger logger.Interface) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: conn, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
		NamingStrategy:         schema.NamingStrategy{SingularTable: true},
		Logger:                 sqlLogger,
	})
	if err != nil {
		t.Fatal(err)
	}
	return db, mock
}

func TestDevelopmentSeederConfiguration(t *testing.T) {
	modes := []string{"", "development", "production", "staging", "developement"}
	flags := []string{"", "false", "true", "TRUE"}
	passwords := []struct {
		name    string
		value   string
		bytes   int
		invalid bool
	}{
		{name: "unset", invalid: true},
		{name: "empty", invalid: true},
		{name: "whitespace", value: " \t", bytes: 2, invalid: true},
		// The escape keeps the two-byte UTF-8 character independent of source encoding.
		{name: "71 bytes", value: strings.Repeat("\u00e9", 35) + "x", bytes: 71},
		{name: "72 bytes", value: strings.Repeat("\u00e9", 36), bytes: 72},
		{name: "73 bytes", value: strings.Repeat("\u00e9", 36) + "x", bytes: 73, invalid: true},
	}
	for _, password := range passwords {
		if got := len(password.value); got != password.bytes {
			t.Fatalf("fixture %q has %d bytes, want %d", password.name, got, password.bytes)
		}
	}
	for _, mode := range modes {
		for _, flag := range flags {
			for _, password := range passwords {
				t.Run("mode="+mode+"/flag="+flag+"/"+password.name, func(t *testing.T) {
					t.Setenv("APP_ENV", mode)
					t.Setenv("SEED_DEV_DATA", flag)
					t.Setenv(developmentSeedPasswordEnv, password.value)
					if password.name == "unset" {
						if err := os.Unsetenv(developmentSeedPasswordEnv); err != nil {
							t.Fatal(err)
						}
					}
					optedIn := mode == "development" && flag == "true"
					wantError := optedIn && password.invalid
					enabled, err := CheckDevelopmentSeeding()
					if enabled != (optedIn && !password.invalid) || (err != nil) != wantError {
						t.Fatal("unexpected development seeder configuration outcome")
					}
					if enabled {
						return
					}
					for _, seed := range []func(*gorm.DB) error{SeedWilayah, SeedUser, SeedLaporan, SeedChat} {
						// A nil DB fails if a disabled or invalid configuration reaches GORM.
						err := seed(nil)
						if (err != nil) != wantError {
							t.Fatal("seeder did not honor the startup configuration")
						}
						if err != nil && (!strings.Contains(err.Error(), developmentSeedPasswordEnv) ||
							(password.value != "" && strings.Contains(err.Error(), password.value))) {
							t.Fatal("seeder returned an unsafe configuration error")
						}
					}
				})
			}
		}
	}
}

func expectSeedPasswordHash(t *testing.T, db *gorm.DB, password string) *int {
	t.Helper()
	calls := 0
	if err := db.Callback().Create().Before("gorm:create").Register("test:verify_seed_password", func(tx *gorm.DB) {
		if user, ok := tx.Statement.Dest.(*models.User); ok {
			calls++
			if bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(password)) != nil {
				t.Error("seeder did not hash the configured password")
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	return &calls
}

func TestSeedLaporanHashesConfiguredPassword(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("SEED_DEV_DATA", "true")
	password := rand.Text()
	t.Setenv(developmentSeedPasswordEnv, password)
	db, mock := newSeederMock(t, logger.Discard)
	hashChecks := expectSeedPasswordHash(t, db, password)
	for _, id := range []int{1, 2} {
		mock.ExpectQuery(seedWilayahLookup).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))
	}
	lookupUser := "SELECT .* FROM .user. WHERE .*email = "
	mock.ExpectQuery(lookupUser).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectExec("INSERT INTO .user.").WillReturnResult(sqlmock.NewResult(3, 1))
	mock.ExpectQuery(lookupUser).WillReturnRows(sqlmock.NewRows([]string{"id"}))

	if err := SeedLaporan(db); err != nil {
		t.Fatal(err)
	}
	if mock.ExpectationsWereMet() != nil || *hashChecks != 1 {
		t.Fatal("report seeder did not create an admin with the configured password hash")
	}
}

func TestSeedUserRedactsAccountCreationFailure(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("SEED_DEV_DATA", "true")
	password := rand.Text()
	t.Setenv(developmentSeedPasswordEnv, password)
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	sqlLogger := logger.New(log.New(&logs, "", 0), logger.Config{LogLevel: logger.Info})
	db, mock := newSeederMock(t, sqlLogger)
	hashChecks := expectSeedPasswordHash(t, db, password)
	for _, id := range []int{1, 2} {
		mock.ExpectQuery(seedWilayahLookup).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))
	}
	const privateDiagnostic = "synthetic-sensitive-driver-diagnostic"
	for i := range 6 {
		if i == 3 {
			mock.ExpectQuery("SELECT .* FROM .user. WHERE .*email = ").WillReturnRows(sqlmock.NewRows([]string{"id"}))
		}
		mock.ExpectQuery(`SELECT count\(\*\) FROM .user.`).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		insert := mock.ExpectExec(`INSERT INTO .user.`)
		if i == 0 {
			insert.WillReturnError(errors.New(privateDiagnostic))
		} else {
			insert.WillReturnResult(sqlmock.NewResult(int64(i), 1))
		}
	}

	if err := SeedUser(db); err != nil {
		t.Fatal(err)
	}
	if mock.ExpectationsWereMet() != nil || *hashChecks != 6 {
		t.Fatal("development account creation did not match the expected DB operations")
	}
	if strings.Contains(logs.String(), privateDiagnostic) || strings.Contains(logs.String(), "INSERT INTO") || strings.Contains(logs.String(), password) {
		t.Fatal("seeder logged private database diagnostics")
	}
	if !strings.Contains(logs.String(), "Gagal membuat akun dummy") {
		t.Fatal("seeder did not report the account creation failure")
	}
}
