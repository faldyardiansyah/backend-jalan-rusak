package config

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"backend-jalan-rusak/models"
	"backend-jalan-rusak/seeders"

	"github.com/cloudinary/cloudinary-go/v2"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	// buat hapus huruf s di database tablenya
	"gorm.io/gorm/schema"
)

var DB *gorm.DB
var Cld *cloudinary.Cloudinary

func ConnectDatabase() {
	dbUser := os.Getenv("DB_USER")
	dbPass := os.Getenv("DB_PASS")
	dbHost := os.Getenv("DB_HOST")
	dbPort := os.Getenv("DB_PORT")
	dbName := os.Getenv("DB_NAME")

	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=True&loc=Local",
		dbUser, dbPass, dbHost, dbPort, dbName,
	)

	// buat membuka koneksi database gunain grom
	var err error
	DB, err = gorm.Open(mysql.Open(dsn), &gorm.Config{
		// buat hapus huruf s
		NamingStrategy: schema.NamingStrategy{
			SingularTable: true,
		},
	})
	if err != nil {
		log.Fatalf("Gagal terhhubung ke database MYSQL: %v", err)
	}

	if sqlDB, errPool := DB.DB(); errPool == nil {
		sqlDB.SetMaxIdleConns(10)
		sqlDB.SetMaxOpenConns(100)
		sqlDB.SetConnMaxLifetime(time.Hour)
	}

	if DB.Migrator().HasTable(&models.LaporanKerusakan{}) {
		var readyColumns int64
		err := DB.Raw(`SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema = DATABASE() AND table_name = 'laporan_kerusakan'
			AND ((column_name = 'severity' AND is_nullable = 'YES'
				AND (column_default IS NULL OR UPPER(column_default) = 'NULL'))
				OR (column_name = 'severity_verification_status' AND is_nullable = 'NO'))`).
			Scan(&readyColumns).Error
		if err != nil || readyColumns != 2 || !DB.Migrator().HasTable(&models.RiwayatPenilaianSeverity{}) {
			log.Fatal("Skema verifikasi keparahan belum siap. Terapkan migrasi SQL Phase 02A sebelum menjalankan Backend.")
		}
	}

	// Konfigurasi AutoMigrate opt-in untuk keamanan database development dan production
	if os.Getenv("APP_ENV") == "production" {
		log.Println("Database: Mode production terdeteksi, AutoMigrate dinonaktifkan demi integritas skema (fail-closed)")
	} else if os.Getenv("AUTO_MIGRATE") == "true" {
		log.Println("Database: Menjalankan AutoMigrate secara eksplisit (AUTO_MIGRATE=true)...")
		err = DB.AutoMigrate(
			&models.User{},
			&models.LaporanKerusakan{},
			&models.RiwayatChat{},
			&models.Wilayah{},
			&models.Notifikasi{},
			&models.UserPreference{},
			&models.RiwayatStatusLaporan{},
			&models.RiwayatPenilaianSeverity{},
		)
		if err != nil {
			log.Fatalf("Gagal melakukan migrasi ke database: %v", err)
		}
		log.Println("Database: AutoMigrate selesai secara sukses")
	} else {
		log.Println("Database: AutoMigrate dinonaktifkan (default aman opt-in). Set AUTO_MIGRATE=true jika ingin menjalankan migrasi skema.")
	}

	if err := runDevelopmentSeeders(func() error {
		for _, seed := range []func(*gorm.DB) error{
			seeders.SeedWilayah, seeders.SeedUser, seeders.SeedLaporan, seeders.SeedChat,
		} {
			if err := seed(DB); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		log.Printf("Database: Seeder dihentikan: %v", err)
	}

	log.Println("Berhasil terhubung ke database MySQL")
}

func runDevelopmentSeeders(seed func() error) error {
	enabled, err := seeders.CheckDevelopmentSeeding()
	if err != nil {
		return err
	}
	if !enabled {
		log.Println("Database: Seeder dilewati. Diperlukan APP_ENV=development dan SEED_DEV_DATA=true")
		return nil
	}

	log.Println("Database: Menjalankan seeder development")
	if err := seed(); err != nil {
		return err
	}
	log.Println("Database: Seeder development selesai")
	return nil
}

func InitCloudinary() {
	cldURL := os.Getenv("CLOUDINARY_URL")
	parsed, err := url.Parse(cldURL)
	if err != nil || parsed.Scheme != "cloudinary" || parsed.User == nil ||
		!cloudinaryName.MatchString(parsed.Host) || (parsed.Path != "" && parsed.Path != "/") ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		log.Fatal("CLOUDINARY_URL tidak valid atau belum dikonfigurasi")
	}

	apiKey := parsed.User.Username()
	apiSecret, _ := parsed.User.Password()
	if strings.TrimSpace(apiKey) == "" || strings.TrimSpace(apiSecret) == "" ||
		parsed.Host != os.Getenv("CLOUDINARY_CLOUD_NAME") ||
		apiKey != os.Getenv("CLOUDINARY_API_KEY") || apiSecret != os.Getenv("CLOUDINARY_API_SECRET") {
		log.Fatal("Konfigurasi Cloudinary untuk startup, upload, dan penghapusan harus cocok")
	}

	Cld, err = newCloudinaryClient(parsed.Host, apiKey, apiSecret)
	if err != nil {
		log.Fatal("Gagal menginisialisasi konfigurasi Cloudinary")
	}

	log.Println("Konfigurasi Cloudinary siap")
}

// GetTestDBName returns the configured test database name (default: "db_jalan_rusak_test").
func GetTestDBName() string {
	if name := os.Getenv("TEST_DB_NAME"); name != "" {
		return name
	}
	return "db_jalan_rusak_test"
}

// GetTestDSN returns the MySQL DSN for testing, strictly preventing connection to db_jalan_rusak.
func GetTestDSN() (string, error) {
	testDB := GetTestDBName()
	devDB := os.Getenv("DB_NAME")
	if devDB == "" {
		devDB = "db_jalan_rusak"
	}

	if testDB == "db_jalan_rusak" || testDB == devDB {
		return "", fmt.Errorf("FAIL-SAFE TRIGGERED: Test database target '%s' matches development database '%s'. Tests are forbidden from mutating persistent development data", testDB, devDB)
	}

	dbUser := os.Getenv("DB_USER")
	if dbUser == "" {
		dbUser = "root"
	}
	dbPass := os.Getenv("DB_PASS")
	dbHost := os.Getenv("DB_HOST")
	if dbHost == "" {
		dbHost = "127.0.0.1"
	}
	dbPort := os.Getenv("DB_PORT")
	if dbPort == "" {
		dbPort = "3306"
	}

	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=True&loc=Local",
		dbUser, dbPass, dbHost, dbPort, testDB,
	)
	return dsn, nil
}

// EnsureTestDB connects to the isolated test database, preventing tests from mutating development data.
func EnsureTestDB() (*gorm.DB, error) {
	testDB := GetTestDBName()
	devDB := os.Getenv("DB_NAME")
	if devDB == "" {
		devDB = "db_jalan_rusak"
	}

	if testDB == "db_jalan_rusak" || testDB == devDB {
		return nil, fmt.Errorf("FAIL-SAFE TRIGGERED: Test database target '%s' matches development database '%s'. Tests are forbidden from mutating persistent development data", testDB, devDB)
	}

	if DB != nil {
		current := DB.Migrator().CurrentDatabase()
		if current == testDB {
			return DB, nil
		}
		// Refuse to reuse any DB connection pointing to dev database!
		DB = nil
	}

	dsn, err := GetTestDSN()
	if err != nil {
		return nil, err
	}

	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		NamingStrategy: schema.NamingStrategy{
			SingularTable: true,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("isolated test database '%s' unavailable: %w", testDB, err)
	}

	current := db.Migrator().CurrentDatabase()
	if current != testDB {
		return nil, fmt.Errorf("FAIL-SAFE: Connected database '%s' does not match target test database '%s'", current, testDB)
	}

	err = db.AutoMigrate(
		&models.User{},
		&models.LaporanKerusakan{},
		&models.RiwayatChat{},
		&models.RiwayatChatBalasan{},
		&models.AdminPUChatWilayah{},
		&models.Wilayah{},
		&models.Notifikasi{},
		&models.UserPreference{},
		&models.RiwayatStatusLaporan{},
		&models.RiwayatPenilaianSeverity{},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to auto-migrate test database '%s': %w", testDB, err)
	}

	DB = db
	return DB, nil
}
