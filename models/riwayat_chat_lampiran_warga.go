package models

// RiwayatChatLampiranWarga is the private image associated with one citizen message.
type RiwayatChatLampiranWarga struct {
	ChatID    uint   `gorm:"primaryKey;autoIncrement:false" json:"-"`
	PublicID  string `json:"-"`
	Format    string `json:"-"`
	MimeType  string `json:"-"`
	SizeBytes uint   `json:"-"`
}

func (RiwayatChatLampiranWarga) TableName() string {
	return "riwayat_chat_lampiran_warga"
}
