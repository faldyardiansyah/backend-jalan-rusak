package controllers

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"backend-jalan-rusak/models"
)

type chatTimelineMessage struct {
	ID                string                     `json:"id"`
	ChatID            uint                       `json:"chat_id"`
	LaporanID         uint                       `json:"laporan_id"`
	SenderType        string                     `json:"sender_type"`
	SenderID          *uint                      `json:"sender_id"`
	SenderName        string                     `json:"sender_name"`
	RecipientID       *uint                      `json:"recipient_id"`
	Text              string                     `json:"text"`
	SentAt            time.Time                  `json:"sent_at"`
	Attachment        *LampiranBalasan           `json:"attachment,omitempty"`
	CitizenAttachment *citizenAttachmentMetadata `json:"citizen_attachment,omitempty"`
	NeedsReply        *bool                      `json:"needs_reply,omitempty"`
	orderID           uint
}

func appendedChatMessage(laporanID uint, reply models.RiwayatChatBalasan) chatTimelineMessage {
	event := chatTimelineMessage{
		ID: fmt.Sprintf("reply-%d", reply.ID), ChatID: reply.ChatID, LaporanID: laporanID,
		SenderType: "admin", SenderID: &reply.SenderID, SenderName: reply.Sender.Name,
		RecipientID: &reply.RecipientID, Text: reply.Pesan, SentAt: reply.CreatedAt, orderID: reply.ID,
	}
	if reply.LampiranURL != "" {
		event.Attachment = &LampiranBalasan{URL: reply.LampiranURL, Nama: reply.LampiranNama, MimeType: reply.LampiranMimeType}
	}
	return event
}

func buildChatHistory(laporanID uint, chats []models.RiwayatChat, replies []models.RiwayatChatBalasan) ([]ChatResponse, []chatTimelineMessage) {
	answered := make(map[uint]struct{}, len(replies))
	for _, reply := range replies {
		answered[reply.ChatID] = struct{}{}
	}
	data := make([]ChatResponse, 0, len(chats))
	events := make([]chatTimelineMessage, 0, len(chats)+len(replies))
	for _, chat := range chats {
		legacy := FormatChatToResponse(chat)
		_, hasAppendedReply := answered[chat.ID]
		needsReply := legacy.MenungguBalasanAdmin && !hasAppendedReply
		projection := legacy
		projection.MenungguBalasanAdmin = needsReply
		data = append(data, projection)
		events = append(events, chatTimelineMessage{
			ID: fmt.Sprintf("citizen-%d", chat.ID), ChatID: chat.ID, LaporanID: laporanID,
			SenderType: "warga", SenderID: &chat.UserID, SenderName: chat.User.Name,
			Text: chat.Pesan, SentAt: chat.CreatedAt, orderID: chat.ID,
			CitizenAttachment: citizenAttachmentFor(chat.LampiranWarga),
			NeedsReply:        &needsReply,
		})
		if legacy.MenungguBalasanAdmin {
			continue
		}
		event := chatTimelineMessage{
			ID: fmt.Sprintf("legacy-%d", chat.ID), ChatID: chat.ID, LaporanID: laporanID,
			SenderType: "admin", SenderID: chat.AdminID, RecipientID: &chat.UserID,
			SentAt: chat.CreatedAt, Attachment: legacy.LampiranBalasan, orderID: chat.ID,
		}
		if chat.Admin != nil {
			event.SenderName = chat.Admin.Name
		}
		if chat.Balasan != nil {
			event.Text = *chat.Balasan
		}
		if chat.DibalasAt != nil {
			event.SentAt = *chat.DibalasAt
		}
		events = append(events, event)
	}
	for _, reply := range replies {
		events = append(events, appendedChatMessage(laporanID, reply))
	}
	sort.SliceStable(events, func(i, j int) bool {
		a, b := events[i], events[j]
		if !a.SentAt.Equal(b.SentAt) {
			return a.SentAt.Before(b.SentAt)
		}
		// IDs are monotonic within each source. For a tie, the legacy table
		// precedes the append-only table and citizen events precede their reply.
		aAppended, bAppended := strings.HasPrefix(a.ID, "reply-"), strings.HasPrefix(b.ID, "reply-")
		if aAppended != bAppended {
			return !aAppended
		}
		return a.orderID < b.orderID
	})
	return data, events
}
