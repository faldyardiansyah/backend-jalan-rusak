package models

import "time"

type RiwayatChatBalasan struct {
	ID               uint
	ChatID           uint
	SenderID         uint
	RecipientID      uint
	Sender           User `gorm:"foreignKey:SenderID"`
	Pesan            string
	LampiranURL      string
	LampiranNama     string
	LampiranMimeType string
	CreatedAt        time.Time
}

func (RiwayatChatBalasan) TableName() string {
	return "riwayat_chat_balasan"
}

type AdminPUChatWilayah struct {
	AdminID   uint `gorm:"primaryKey;autoIncrement:false"`
	WilayahID uint `gorm:"primaryKey;autoIncrement:false"`
}

func (AdminPUChatWilayah) TableName() string {
	return "admin_pu_chat_wilayah"
}
