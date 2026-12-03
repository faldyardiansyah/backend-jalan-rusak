package seeders

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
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

func TestSeedUserDirectDevelopmentGuard(t *testing.T) {
	cases := []struct {
		name   string
		appEnv string
		flag   string
		allow  bool
	}{
		{name: "development enabled", appEnv: "development", flag: "true", allow: true},
		{name: "development disabled", appEnv: "development", flag: "false"},
		{name: "development without opt-in", appEnv: "development"},
		{name: "production", appEnv: "production", flag: "true"},
		{name: "staging", appEnv: "staging", flag: "true"},
		{name: "missing mode with opt-in", flag: "true"},
		{name: "misspelled mode", appEnv: "developement", flag: "true"},
		{name: "missing mode with opt-out", flag: "false"},
		{name: "defaults"},
		{name: "invalid opt-in value", appEnv: "development", flag: "TRUE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("APP_ENV", tc.appEnv)
			t.Setenv("SEED_DEV_DATA", tc.flag)
			if !tc.allow {
				// A nil DB ensures the guard runs before GORM can be used.
				SeedUser(nil)
				SeedLaporan(nil)
				SeedChat(nil)
				return
			}
			db, mock := newSeederMock(t, logger.Discard)
			mock.ExpectQuery(seedWilayahLookup).WillReturnRows(sqlmock.NewRows([]string{"id"}))
			SeedUser(db)
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSeedUserRedactsAccountCreationFailure(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("SEED_DEV_DATA", "true")
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	sqlLogger := logger.New(log.New(&logs, "", 0), logger.Config{LogLevel: logger.Info})
	db, mock := newSeederMock(t, sqlLogger)
	for _, id := range []int{1, 2} {
		mock.ExpectQuery(seedWilayahLookup).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))
	}
	const privateDiagnostic = "synthetic-sensitive-driver-diagnostic"
	for i := range 6 {
		mock.ExpectQuery(`SELECT count\(\*\) FROM .user.`).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		insert := mock.ExpectExec(`INSERT INTO .user.`)
		if i == 0 {
			insert.WillReturnError(errors.New(privateDiagnostic))
		} else {
			insert.WillReturnResult(sqlmock.NewResult(int64(i), 1))
		}
	}

	SeedUser(db)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal("development account creation did not match the expected DB operations")
	}
	if strings.Contains(logs.String(), privateDiagnostic) || strings.Contains(logs.String(), "INSERT INTO") {
		t.Fatal("seeder logged private database diagnostics")
	}
	if !strings.Contains(logs.String(), "Gagal membuat akun dummy") {
		t.Fatal("seeder did not report the account creation failure")
	}
}
