package controllers

import (
	"backend-jalan-rusak/utils"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/models"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
)

func chatTestRouter(role models.UserRole, id uint) *gin.Engine {
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("role", string(role))
		c.Set("user_id", id)
	})
	r.GET("/laporan/:id/chat", GetChatByLaporanID)
	r.POST("/laporan/:id/chat", SendPesanWarga)
	r.PUT("/chat/:chat_id", ReplyPesanAdmin)
	r.GET("/chat/attachments/:chat_id", GetLampiranChatWarga)
	r.GET("/inbox", GetAdminInbox)
	return r
}

func chatTestRequest(router *gin.Engine, method, path string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.Header.Set("Content-Type", contentType)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

const chatReportQuery = `SELECT .* FROM .laporan_kerusakan. WHERE \(?id = \? AND deleted_at IS NULL`
const legacyChatQuery = `SELECT .* FROM .riwayat_chat.`

func chatReportRows(id int, road string, region int) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "user_id", "jenis_jalan", "wilayah_id"}).AddRow(id, 7, road, region)
}

func chatTestDB(t *testing.T) sqlmock.Sqlmock {
	t.Helper()
	db, mock := googleMockDB(t)
	previous := config.DB
	config.DB = db
	t.Cleanup(func() { config.DB = previous })
	return mock
}

func TestReleaseChatAppendsConcurrentRepliesAndKeepsLegacy(t *testing.T) {
	mock := chatTestDB(t)
	stamp := time.Now().Add(-time.Hour)
	legacyAttachment := "https://example.invalid/legacy.png"
	newAttachment := "https://example.invalid/new.png"
	rows := func(legacy bool) *sqlmock.Rows {
		cols := []string{"id", "laporan_kerusakan_id", "user_id", "pesan", "created_at", "admin_id", "balasan", "dibalas_at", "lampiran_balasan_url"}
		if legacy {
			return sqlmock.NewRows(cols).AddRow(9, 41, 7, "Pesan warga", stamp, 4, "Balasan tersimpan", stamp.Add(time.Minute), legacyAttachment)
		}
		return sqlmock.NewRows(cols).AddRow(9, 41, 7, "Pesan warga", stamp, nil, nil, nil, nil)
	}

	mock.ExpectQuery(chatReportQuery).WillReturnRows(chatReportRows(41, "kabupaten", 5))
	mock.ExpectExec(`INSERT INTO .riwayat_chat. `).WillReturnResult(sqlmock.NewResult(9, 1))
	mock.ExpectQuery(legacyChatQuery).WillReturnRows(rows(false))
	mock.ExpectQuery(`SELECT .* FROM .user.`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectQuery(`SELECT .* FROM .user.`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	warga := chatTestRouter(models.RoleWarga, 7)
	response := chatTestRequest(warga, "POST", "/laporan/41/chat", strings.NewReader(`{"pesan":"Pesan warga"}`), "application/json")
	if response.Code != 200 {
		t.Fatalf("citizen message: HTTP %d", response.Code)
	}

	originalUpload, originalDelete := chatAttachmentUploader, chatAttachmentDeleter
	chatAttachmentUploader = func(context.Context, *multipart.FileHeader, utils.MediaScope) (string, error) {
		return newAttachment, nil
	}
	deletions := 0
	chatAttachmentDeleter = func(string, utils.MediaScope) error { deletions++; return nil }
	t.Cleanup(func() { chatAttachmentUploader, chatAttachmentDeleter = originalUpload, originalDelete })

	addExpectations := func(id int64, message, url, name, mime string) {
		mock.ExpectQuery(legacyChatQuery).WillReturnRows(rows(true))
		mock.ExpectQuery(chatReportQuery).WillReturnRows(chatReportRows(41, "kabupaten", 5))
		mock.ExpectExec(`INSERT INTO .riwayat_chat_balasan.`).
			WithArgs(9, 4, 7, message, url, name, mime, sqlmock.AnyArg()).
			WillReturnResult(sqlmock.NewResult(id, 1))
		mock.ExpectExec(`INSERT INTO .notifikasi.`).WillReturnResult(sqlmock.NewResult(id, 1))
	}
	admin := chatTestRouter(models.RoleSuperAdmin, 4)
	body := new(bytes.Buffer)
	form := multipart.NewWriter(body)
	if err := form.WriteField("balasan", "Balasan dengan foto"); err != nil {
		t.Fatal(err)
	}
	attachment, err := form.CreateFormFile("lampiran", "fixture.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := attachment.Write([]byte("\x89PNG\r\n\x1a\n")); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	addExpectations(20, "Balasan dengan foto", newAttachment, "fixture.png", "image/png")
	response = chatTestRequest(admin, "PUT", "/chat/9", body, form.FormDataContentType())
	if response.Code != 200 || deletions != 0 {
		t.Fatalf("attachment reply: HTTP %d, deletion count %d", response.Code, deletions)
	}

	mock.MatchExpectationsInOrder(false)
	addExpectations(21, "Balasan A", "", "", "")
	addExpectations(22, "Balasan B", "", "", "")
	var wait sync.WaitGroup
	start := make(chan struct{})
	eventIDs := make(chan string, 2)
	for _, message := range []string{"Balasan A", "Balasan B"} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			payload, _ := json.Marshal(map[string]string{"balasan": message})
			w := chatTestRequest(admin, "PUT", "/chat/9", bytes.NewReader(payload), "application/json")
			var result struct {
				Event chatTimelineMessage `json:"message_event"`
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
				t.Errorf("concurrent reply: HTTP %d", w.Code)
			}
			eventIDs <- result.Event.ID
		}()
	}
	close(start)
	wait.Wait()
	close(eventIDs)
	ids := map[string]bool{}
	for id := range eventIDs {
		ids[id] = true
	}
	if !ids["reply-21"] || !ids["reply-22"] {
		t.Fatal("the concurrent calls did not insert independent message events")
	}
	if response := chatTestRequest(warga, "PUT", "/chat/9", strings.NewReader(`{"balasan":"Tidak diizinkan"}`), "application/json"); response.Code != 403 {
		t.Fatal("citizen must not send an admin reply")
	}

	mock.MatchExpectationsInOrder(true)
	mock.ExpectQuery(chatReportQuery).WillReturnRows(chatReportRows(41, "kabupaten", 5))
	mock.ExpectQuery(legacyChatQuery).WillReturnRows(rows(true))
	mock.ExpectQuery(`SELECT .* FROM .user.`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(4))
	mock.ExpectQuery(`SELECT .* FROM .user.`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	readTime := stamp.Add(time.Minute * 2)
	mock.ExpectQuery(`SELECT .* FROM .riwayat_chat_balasan.`).WillReturnRows(
		sqlmock.NewRows([]string{"id", "chat_id", "sender_id", "recipient_id", "pesan", "lampiran_url", "lampiran_nama", "lampiran_mime_type", "created_at"}).
			AddRow(22, 9, 4, 7, "Balasan B", "", "", "", readTime.Add(time.Second)).
			AddRow(21, 9, 4, 7, "Balasan A", "", "", "", readTime.Add(time.Second)).
			AddRow(20, 9, 4, 7, "Balasan dengan foto", newAttachment, "fixture.png", "image/png", readTime),
	)
	mock.ExpectQuery(`SELECT .* FROM .user.`).WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(4, "Admin uji"))
	mock.ExpectQuery(`SELECT .* FROM .riwayat_chat_lampiran_warga.`).
		WillReturnRows(sqlmock.NewRows([]string{"chat_id"}))
	response = chatTestRequest(warga, "GET", "/laporan/41/chat", nil, "")
	var history struct{ Messages []chatTimelineMessage }
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &history) != nil || len(history.Messages) != 5 {
		t.Fatalf("history reload: HTTP %d", response.Code)
	}
	for i, id := range []string{"citizen-9", "legacy-9", "reply-20", "reply-21", "reply-22"} {
		if history.Messages[i].ID != id || history.Messages[i].LaporanID != 41 {
			t.Fatalf("history has wrong event at position %d", i)
		}
	}
	if history.Messages[1].Attachment == nil || history.Messages[1].Attachment.URL != legacyAttachment ||
		history.Messages[2].Attachment == nil || history.Messages[2].Attachment.URL != newAttachment ||
		history.Messages[2].RecipientID == nil || *history.Messages[2].RecipientID != 7 ||
		history.Messages[2].SenderName != "Admin uji" {
		t.Fatal("historical attachment or reply metadata was lost")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestReleasePUChatUsesAssignedKabupatenForReadsAndReplies(t *testing.T) {
	mock := chatTestDB(t)
	router := chatTestRouter(models.RoleAdminPu, 4)
	scopeQuery := `SELECT laporan_kerusakan.id FROM .laporan_kerusakan. .*jenis_jalan = \?.*EXISTS .*FROM admin_pu_chat_wilayah .*actor.deleted_at IS NULL.*region.deleted_at IS NULL.*grant_row.admin_id = \? AND actor.role = \?.*grant_row.wilayah_id = laporan_kerusakan.wilayah_id.*laporan_kerusakan.id = \?`
	for _, tc := range []struct {
		name, road     string
		report, region int
		granted        bool
	}{
		{"Kabupaten granted", "kabupaten", 41, 5, true},
		{"Kabupaten other", "kabupaten", 42, 6, false},
		{"Provinsi same wilayah", "provinsi", 43, 5, false},
		{"Nasional same wilayah", "nasional", 44, 5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, method := range []string{"GET", "PUT"} {
				path := fmt.Sprintf("/laporan/%d/chat?wilayah_id=5", tc.report)
				if method == "PUT" {
					path = "/chat/9?wilayah_id=5"
					mock.ExpectQuery(legacyChatQuery).WillReturnRows(sqlmock.NewRows([]string{"id", "laporan_kerusakan_id", "user_id"}).AddRow(9, tc.report, 7))
				}
				mock.ExpectQuery(chatReportQuery).WillReturnRows(chatReportRows(tc.report, tc.road, tc.region))
				if tc.road == "kabupaten" {
					rows := sqlmock.NewRows([]string{"id"})
					if tc.granted {
						rows.AddRow(tc.report)
					}
					mock.ExpectQuery(scopeQuery).WithArgs("kabupaten", 4, string(models.RoleAdminPu), tc.report, 1).WillReturnRows(rows)
				}
				status := 403
				if tc.granted {
					status = 200
					if method == "GET" {
						mock.ExpectQuery(legacyChatQuery).WillReturnRows(sqlmock.NewRows([]string{"id"}))
					} else {
						mock.ExpectExec(`INSERT INTO .riwayat_chat_balasan.`).WillReturnResult(sqlmock.NewResult(20, 1))
						mock.ExpectExec(`INSERT INTO .notifikasi.`).WillReturnResult(sqlmock.NewResult(21, 1))
					}
				}
				response := chatTestRequest(router, method, path, strings.NewReader(`{"balasan":"Pesan uji"}`), "application/json")
				if response.Code != status {
					t.Fatalf("%s: want HTTP %d, got %d", method, status, response.Code)
				}
			}
		})
	}
	mock.ExpectQuery(`SELECT .*JOIN \(SELECT .*laporan_kerusakan.jenis_jalan = \?.*EXISTS .*FROM admin_pu_chat_wilayah .*actor.role = \?.*grant_row.wilayah_id = laporan_kerusakan.wilayah_id`).
		WithArgs("kabupaten", 4, string(models.RoleAdminPu), 1, 1).
		WillReturnRows(sqlmock.NewRows([]string{"laporan_id", "jenis_jalan", "wilayah_id"}).AddRow(41, "kabupaten", 5))
	response := chatTestRequest(router, "GET", "/inbox?wilayah_id=6", nil, "")
	var inbox struct{ Data []AdminInboxItem }
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &inbox) != nil ||
		len(inbox.Data) != 1 || inbox.Data[0].LaporanID != 41 {
		t.Fatalf("inbox scope: HTTP %d", response.Code)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
