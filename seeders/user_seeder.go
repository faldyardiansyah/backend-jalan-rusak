package seeders

import (
	"errors"
	"log"
	"os"
	"strings"

	"backend-jalan-rusak/models"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const developmentSeedPasswordEnv = "SEED_DEV_PASSWORD"

// CheckDevelopmentSeeding validates startup configuration before any seeder runs.
func CheckDevelopmentSeeding() (bool, error) {
	password, err := developmentSeedingPassword()
	return password != "", err
}

// An empty password without an error means seeding is disabled.
func developmentSeedingPassword() (string, error) {
	if os.Getenv("APP_ENV") != "development" || os.Getenv("SEED_DEV_DATA") != "true" {
		return "", nil
	}
	password := os.Getenv(developmentSeedPasswordEnv)
	if strings.TrimSpace(password) == "" {
		return "", errors.New("SEED_DEV_PASSWORD wajib diisi untuk seeder development")
	}
	if len(password) > 72 {
		return "", errors.New("SEED_DEV_PASSWORD melebihi batas 72 byte")
	}
	return password, nil
}

func hashDevelopmentSeedPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", errors.New("gagal mengenkripsi sandi seeder development")
	}
	return string(hash), nil
}

func SeedUser(db *gorm.DB) error {
	password, err := developmentSeedingPassword()
	if err != nil || password == "" {
		return err
	}
	hashedPassword, err := hashDevelopmentSeedPassword(password)
	if err != nil {
		return err
	}
	// SQL diagnostics can include the seeded password hash.
	db = db.Session(&gorm.Session{Logger: logger.Discard})

	var wilayahIndramayu models.Wilayah
	if err := db.Where("nama = ?", "Indramayu").First(&wilayahIndramayu).Error; err != nil {
		log.Println("Seeder User: Wilayah Indramayu belum tersedia, lewati seed user")
		return nil
	}

	var wilayahLobenerLor models.Wilayah
	if err := db.Where("nama = ?", "Lobener Lor").First(&wilayahLobenerLor).Error; err != nil {
		log.Println("Seeder User: Wilayah Lobener Lor belum tersedia, lewati seed user")
		return nil
	}

	// 1. Super Admin
	seedUserItem(db, models.User{
		Name:     "Super Admin",
		Email:    "superadmin@gmail.com",
		Password: hashedPassword,
		Role:     models.RoleSuperAdmin,
	})

	// 2. Admin PU
	seedUserItem(db, models.User{
		Name:     "Admin Dinas PU",
		Email:    "adminpu@gmail.com",
		Password: hashedPassword,
		Role:     models.RoleAdminPu,
	})

	// 3. Admin Pemdes Lobener Lor
	seedUserItem(db, models.User{
		Name:      "Admin Dinas Pemdes",
		Email:     "adminpemdes@gmail.com",
		Password:  hashedPassword,
		Role:      models.RoleAdminPemdes,
		WilayahID: &wilayahLobenerLor.ID,
	})

	// 4. Warga 1: Faldy Ardiansyah (Existing User "Warga" dengan email faldy@gmail.com)
	var existingWarga models.User
	if err := db.Where("email = ?", "faldy@gmail.com").First(&existingWarga).Error; err == nil {
		existingWarga.Name = "Faldy Ardiansyah"
		existingWarga.WilayahID = &wilayahLobenerLor.ID
		db.Save(&existingWarga)
	} else {
		seedUserItem(db, models.User{
			Name:      "Faldy Ardiansyah",
			Email:     "faldy@gmail.com",
			Password:  hashedPassword,
			Role:      models.RoleWarga,
			WilayahID: &wilayahLobenerLor.ID,
		})
	}

	// 5. Warga 2: Siti Aminah
	seedUserItem(db, models.User{
		Name:      "Siti Aminah",
		Email:     "siti.aminah@roadis.local",
		Password:  hashedPassword,
		Role:      models.RoleWarga,
		WilayahID: &wilayahLobenerLor.ID,
	})

	// 6. Warga 3: Bambang Prasetyo
	seedUserItem(db, models.User{
		Name:      "Bambang Prasetyo",
		Email:     "bambang.prasetyo@roadis.local",
		Password:  hashedPassword,
		Role:      models.RoleWarga,
		WilayahID: &wilayahLobenerLor.ID,
	})

	log.Println("Seeder: Berhasil memastikan data dummy user (idempotent)")
	return nil
}

func seedUserItem(db *gorm.DB, u models.User) {
	var count int64
	db.Model(&models.User{}).Where("email = ?", u.Email).Count(&count)
	if count == 0 {
		if err := db.Create(&u).Error; err != nil {
			log.Printf("Seeder User: Gagal membuat akun dummy untuk role %s", u.Role)
		}
	} else {
		db.Model(&models.User{}).Where("email = ?", u.Email).Updates(map[string]interface{}{
			"name":       u.Name,
			"wilayah_id": u.WilayahID,
		})
	}
}
