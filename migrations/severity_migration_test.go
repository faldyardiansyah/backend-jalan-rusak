package migrations

import (
	"database/sql"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestSeverityMigrationPreservesLegacyAndAudit(t *testing.T) {
	dsn := os.Getenv("ROADIS_SEVERITY_MIGRATION_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a dedicated empty database on an isolated local MySQL instance")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid migration test DSN")
	}
	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil || cfg.Net != "tcp" || host != "127.0.0.1" || port == "3306" ||
		!strings.HasPrefix(cfg.DBName, "roadis_phase02a_migration") || !strings.HasSuffix(cfg.DBName, "_test") {
		t.Fatal("migration test requires a dedicated test schema on a separate local port")
	}
	cfg.MultiStatements = true
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var tableCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE()`).Scan(&tableCount); err != nil {
		t.Fatal(err)
	}
	if tableCount != 0 {
		t.Fatal("migration test schema must be empty")
	}
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE laporan_kerusakan (
		id bigint unsigned NOT NULL AUTO_INCREMENT PRIMARY KEY,
		severity varchar(50) NULL DEFAULT 'belum_dinilai',
		ai_model varchar(100) NULL,
		ai_confidence decimal(5,4) NULL,
		deleted_at datetime(3) NULL
	) ENGINE=InnoDB`)
	defer func() {
		if _, err := db.Exec("DROP TABLE IF EXISTS riwayat_penilaian_severity, laporan_kerusakan"); err != nil {
			t.Error(err)
		}
	}()
	exec(`INSERT INTO laporan_kerusakan (severity, ai_model, ai_confidence, deleted_at) VALUES
		('berat', 'yolov11', 0.98, NULL),
		('belum_dinilai', NULL, NULL, NOW()),
		(NULL, NULL, NULL, NULL),
		('', NULL, NULL, NULL)`)

	apply := func(name string) {
		t.Helper()
		script, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		exec(string(script))
	}
	apply("20261201_severity_verification_up.sql")
	legacy := []sql.NullString{
		{String: "berat", Valid: true}, {String: "belum_dinilai", Valid: true}, {}, {String: "", Valid: true},
	}
	for i, want := range legacy {
		var official, historic sql.NullString
		var status string
		err := db.QueryRow(`SELECT severity, severity_legacy, severity_verification_status
			FROM laporan_kerusakan WHERE id = ?`, i+1).Scan(&official, &historic, &status)
		if err != nil || official.Valid || historic != want || status != "pending" {
			t.Fatalf("legacy row %d: official=%v legacy=%v status=%q err=%v", i+1, official, historic, status, err)
		}
	}
	var model string
	var confidence float64
	if err := db.QueryRow("SELECT ai_model, ai_confidence FROM laporan_kerusakan WHERE id = 1").Scan(&model, &confidence); err != nil ||
		model != "yolov11" || confidence != 0.98 {
		t.Fatalf("legacy model/confidence lost: %v %v %v", model, confidence, err)
	}
	exec("INSERT INTO laporan_kerusakan (ai_severity_estimate) VALUES ('ringan')")
	var newSeverity sql.NullString
	var newStatus string
	if err := db.QueryRow("SELECT severity, severity_verification_status FROM laporan_kerusakan WHERE id = 5").
		Scan(&newSeverity, &newStatus); err != nil || newSeverity.Valid || newStatus != "pending" {
		t.Fatalf("new report defaults: %v %q %v", newSeverity, newStatus, err)
	}
	exec(`UPDATE laporan_kerusakan SET severity = 'sedang', severity_verification_status = 'verified',
		severity_verified_by = 17, severity_verified_at = UTC_TIMESTAMP(3) WHERE id = 5`)
	exec(`INSERT INTO riwayat_penilaian_severity
		(laporan_id, new_severity, ai_severity_estimate, decision, admin_id, admin_name, admin_role, note, verified_at)
		VALUES (5, 'sedang', 'ringan', 'correct_ai', 17, 'Admin Test', 'super_admin', 'Inspeksi', UTC_TIMESTAMP(3))`)
	apply("20261201_severity_verification_down.sql")
	for i, want := range legacy {
		var restored, historic sql.NullString
		err := db.QueryRow("SELECT severity, severity_legacy FROM laporan_kerusakan WHERE id = ?", i+1).
			Scan(&restored, &historic)
		if err != nil || restored != want || historic != want {
			t.Fatalf("rollback row %d: severity=%v legacy=%v err=%v", i+1, restored, historic, err)
		}
	}
	var verified, estimate string
	if err := db.QueryRow("SELECT severity, ai_severity_estimate FROM laporan_kerusakan WHERE id = 5").Scan(&verified, &estimate); err != nil ||
		verified != "sedang" || estimate != "ringan" {
		t.Fatalf("rollback lost verified assessment or estimate: %q %q %v", verified, estimate, err)
	}
	var events int
	if err := db.QueryRow("SELECT COUNT(*) FROM riwayat_penilaian_severity WHERE laporan_id = 5").Scan(&events); err != nil || events != 1 {
		t.Fatalf("rollback lost audit: count=%d err=%v", events, err)
	}
	exec("INSERT INTO laporan_kerusakan (ai_model) VALUES (NULL)")
	var rollbackDefault string
	if err := db.QueryRow("SELECT severity FROM laporan_kerusakan WHERE id = 6").Scan(&rollbackDefault); err != nil || rollbackDefault != "belum_dinilai" {
		t.Fatalf("rollback did not restore severity default: %q %v", rollbackDefault, err)
	}
}
