package models

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

const (
	SeverityPending  = "pending"
	SeverityVerified = "verified"
)

// ReportAI records the AI metadata submitted with a report.
type ReportAI struct {
	AIProvider         *string         `json:"ai_provider" gorm:"column:ai_provider;type:varchar(20)"`
	AIModel            string          `json:"ai_model" gorm:"column:ai_model;type:varchar(100)"`
	AIConfidence       *float64        `json:"ai_confidence" gorm:"column:ai_confidence;type:decimal(5,4)"`
	AIConfidenceType   *string         `json:"ai_confidence_type" gorm:"column:ai_confidence_type;type:varchar(30)"`
	AIDamageType       *string         `json:"ai_damage_type" gorm:"column:ai_damage_type;type:varchar(150)"`
	AISeverityEstimate *string         `json:"ai_severity_estimate" gorm:"column:ai_severity_estimate;type:varchar(50)"`
	AIDetections       json.RawMessage `json:"ai_detections" gorm:"column:ai_detections;type:json"`
	AIRequestedEngine  *string         `json:"ai_requested_engine" gorm:"column:ai_requested_engine;type:varchar(20)"`
	AIFallbackUsed     *bool           `json:"ai_fallback_used" gorm:"column:ai_fallback_used;type:boolean"`
	AIFallbackReason   *string         `json:"ai_fallback_reason" gorm:"column:ai_fallback_reason;type:varchar(255)"`
}

type LaporanKerusakan struct {
	gorm.Model
	UserID                     uint       `json:"user_id" gorm:"not null"`
	User                       User       `json:"user" gorm:"foreignKey:UserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;"`
	WilayahID                  uint       `json:"wilayah_id" gorm:"not null"`
	Wilayah                    Wilayah    `json:"wilayah" gorm:"foreignKey:WilayahID"`
	JenisJalan                 string     `json:"jenis_jalan" gorm:"type:varchar(50);not null"`
	Judul                      string     `json:"judul" gorm:"type:varchar(150);not null"`
	Deskripsi                  string     `json:"deskripsi" gorm:"type:text;not null"`
	Latitude                   float64    `json:"latitude" gorm:"not null"`
	Longitude                  float64    `json:"longitude" gorm:"not null"`
	ImageURL                   string     `json:"image_url" gorm:"type:text;not null"`
	TipeKerusakan              string     `json:"tipe_kerusakan" gorm:"type:varchar(150);not null"`
	Status                     string     `json:"status" gorm:"type:varchar(50);default:'menunggu';not null"`
	Severity                   *string    `json:"severity" gorm:"type:varchar(50)"`
	SeverityVerificationStatus string     `json:"severity_verification_status" gorm:"type:varchar(20);not null;default:pending"`
	SeverityVerifiedBy         *uint      `json:"severity_verified_by"`
	SeverityVerifiedAt         *time.Time `json:"severity_verified_at" gorm:"precision:3"`
	SeverityLegacy             *string    `json:"severity_legacy" gorm:"type:varchar(50)"`
	ReportAI                   `gorm:"embedded"`
	DitugaskanKe               string `json:"ditugaskan_ke" gorm:"type:varchar(150)"`
	FotoBukti                  string `json:"foto_bukti" gorm:"type:text"`
	CatatanAdmin               string `json:"catatan_admin" gorm:"type:text"`
}

func ValidSeverity(severity string) bool {
	switch severity {
	case "ringan", "sedang", "berat":
		return true
	default:
		return false
	}
}
