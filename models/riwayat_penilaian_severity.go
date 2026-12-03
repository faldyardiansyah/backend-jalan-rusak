package models

import "time"

type RiwayatPenilaianSeverity struct {
	ID                 uint              `json:"id" gorm:"primaryKey;autoIncrement"`
	LaporanID          uint              `json:"laporan_id" gorm:"not null;index:idx_penilaian_severity_chronology,priority:1"`
	Laporan            *LaporanKerusakan `json:"-" gorm:"foreignKey:LaporanID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	PreviousSeverity   *string           `json:"previous_severity" gorm:"type:varchar(50)"`
	NewSeverity        string            `json:"new_severity" gorm:"type:varchar(50);not null"`
	AISeverityEstimate *string           `json:"ai_severity_estimate" gorm:"type:varchar(50)"`
	Decision           string            `json:"decision" gorm:"type:varchar(30);not null"`
	AdminID            uint              `json:"admin_id" gorm:"not null"`
	AdminName          string            `json:"admin_name" gorm:"type:varchar(150);not null"`
	AdminRole          UserRole          `json:"admin_role" gorm:"type:varchar(50);not null"`
	Note               string            `json:"note" gorm:"type:text;not null"`
	VerifiedAt         time.Time         `json:"verified_at" gorm:"precision:3;not null;index:idx_penilaian_severity_chronology,priority:2"`
}

func (RiwayatPenilaianSeverity) TableName() string {
	return "riwayat_penilaian_severity"
}
