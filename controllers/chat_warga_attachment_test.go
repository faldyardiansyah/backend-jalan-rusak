package controllers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"backend-jalan-rusak/models"
	"backend-jalan-rusak/utils"

	"github.com/DATA-DOG/go-sqlmock"
)

var syntheticChatPNG = []byte("\x89PNG\r\n\x1a\n")

const syntheticChatAssetID = "roadis/chat-warga/41/000000000000000000000000000000ab"
const citizenChatImageQuery = `SELECT .* FROM .riwayat_chat_lampiran_warga.`

func citizenChatForm(t *testing.T, text string, images ...[]byte) (*bytes.Buffer, string) {
	t.Helper()
	body := new(bytes.Buffer)
	form := multipart.NewWriter(body)
	if err := form.WriteField("pesan", text); err != nil {
		t.Fatal(err)
	}
	for _, image := range images {
		// The declared octet-stream type and filename are intentionally unrelated to the image.
		file, err := form.CreateFormFile("lampiran", "photo.bin")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(image); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return body, form.FormDataContentType()
}

func TestCitizenChatImageValidation(t *testing.T) {
	original := uploadCitizenChatImage
	t.Cleanup(func() { uploadCitizenChatImage = original })
	uploadCitizenChatImage = func(context.Context, *multipart.FileHeader, uint, string) (utils.PrivateChatAsset, error) {
		t.Fatal("invalid input reached Cloudinary")
		return utils.PrivateChatAsset{}, nil
	}
	for _, test := range []struct {
		name   string
		files  [][]byte
		status int
	}{
		{"wrong MIME", [][]byte{[]byte("<svg>invalid</svg>")}, 415},
		{"empty file", [][]byte{{}}, 415},
		{"two files", [][]byte{syntheticChatPNG, syntheticChatPNG}, 400},
		{"file too large", [][]byte{make([]byte, MaxChatAttachmentSizeBytes+1)}, 413},
		{"request too large", [][]byte{make([]byte, MaxChatAttachmentSizeBytes+128*1024)}, 413},
		{"no text or image", nil, 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			body, contentType := citizenChatForm(t, "", test.files...)
			response := chatTestRequest(chatTestRouter(models.RoleWarga, 7), "POST", "/laporan/41/chat", body, contentType)
			if response.Code != test.status {
				t.Fatalf("wanted HTTP %d, got %d", test.status, response.Code)
			}
		})
	}
}

func TestCitizenChatImagesAreCommittedWithNewMessagesAndReloaded(t *testing.T) {
	mock := chatTestDB(t)
	original := uploadCitizenChatImage
	t.Cleanup(func() { uploadCitizenChatImage = original })
	uploadCitizenChatImage = func(_ context.Context, _ *multipart.FileHeader, reportID uint, mime string) (utils.PrivateChatAsset, error) {
		if reportID != 41 || mime != "image/png" {
			t.Fatal("unexpected upload metadata")
		}
		return utils.PrivateChatAsset{PublicID: syntheticChatAssetID, Format: "png"}, nil
	}
	router := chatTestRouter(models.RoleWarga, 7)
	stamp := time.Now()
	for _, test := range []struct {
		id   int64
		text string
	}{
		{9, "teks lama"}, {10, ""}, {11, "foto dan teks"},
	} {
		mock.ExpectQuery(chatReportQuery).WillReturnRows(chatReportRows(41, "desa", 0))
		if test.id != 9 {
			mock.ExpectBegin()
		}
		mock.ExpectExec(`INSERT INTO .riwayat_chat. `).WillReturnResult(sqlmock.NewResult(test.id, 1))
		if test.id != 9 {
			mock.ExpectExec(`INSERT INTO .riwayat_chat_lampiran_warga.`).
				WithArgs(test.id, syntheticChatAssetID, "png", "image/png", len(syntheticChatPNG)).
				WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
		}
		mock.ExpectQuery(legacyChatQuery).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(test.id))
		var body bytes.Buffer
		contentType := "application/json"
		if test.id == 9 {
			body.WriteString(`{"pesan":"teks lama"}`)
		} else {
			form, mime := citizenChatForm(t, test.text, syntheticChatPNG)
			body, contentType = *form, mime
		}
		response := chatTestRequest(router, "POST", "/laporan/41/chat", &body, contentType)
		if response.Code != 200 {
			t.Fatalf("send for %d got HTTP %d", test.id, response.Code)
		}
	}

	mock.ExpectQuery(chatReportQuery).WillReturnRows(chatReportRows(41, "desa", 0))
	mock.ExpectQuery(legacyChatQuery).WillReturnRows(
		sqlmock.NewRows([]string{"id", "laporan_kerusakan_id", "user_id", "created_at", "pesan"}).
			AddRow(9, 41, 7, stamp, "teks lama").
			AddRow(10, 41, 7, stamp.Add(time.Second), "").
			AddRow(11, 41, 7, stamp.Add(2*time.Second), "foto dan teks"))
	mock.ExpectQuery(`SELECT .* FROM .user.`).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectQuery(`SELECT .* FROM .riwayat_chat_balasan.`).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(citizenChatImageQuery).WillReturnRows(
		sqlmock.NewRows([]string{"chat_id", "public_id", "format", "mime_type", "size_bytes"}).
			AddRow(10, syntheticChatAssetID, "png", "image/png", len(syntheticChatPNG)).
			AddRow(11, syntheticChatAssetID, "png", "image/png", len(syntheticChatPNG)))
	response := chatTestRequest(router, "GET", "/laporan/41/chat", nil, "")
	var payload struct{ Messages []chatTimelineMessage }
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &payload) != nil || len(payload.Messages) != 3 {
		t.Fatalf("reload history: HTTP %d", response.Code)
	}
	events := payload.Messages
	if events[0].Text != "teks lama" || events[0].CitizenAttachment != nil ||
		events[1].Text != "" || events[1].CitizenAttachment == nil || events[1].CitizenAttachment.Path != "/chat/attachments/10" ||
		events[2].Text != "foto dan teks" || events[2].CitizenAttachment == nil || events[2].CitizenAttachment.Path != "/chat/attachments/11" {
		t.Fatal("attachment or text moved to another message")
	}
	if strings.Contains(response.Body.String(), syntheticChatAssetID) {
		t.Fatal("history leaked the storage identifier")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCitizenChatImageFailureDoesNotPersistPartialMessages(t *testing.T) {
	for _, test := range []struct {
		name           string
		uploadFails    bool
		linkCount      int
		countFails     bool
		deleteExpected bool
	}{
		{name: "upload rejected", uploadFails: true},
		{name: "transaction rolled back", deleteExpected: true},
		{name: "possibly committed asset", linkCount: 1},
		{name: "database unavailable during link check", countFails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			mock := chatTestDB(t)
			originalUpload, originalDelete := uploadCitizenChatImage, deleteCitizenChatImage
			t.Cleanup(func() { uploadCitizenChatImage, deleteCitizenChatImage = originalUpload, originalDelete })
			uploadCitizenChatImage = func(context.Context, *multipart.FileHeader, uint, string) (utils.PrivateChatAsset, error) {
				if test.uploadFails {
					return utils.PrivateChatAsset{}, errors.New("synthetic provider error")
				}
				return utils.PrivateChatAsset{PublicID: syntheticChatAssetID, Format: "png"}, nil
			}
			deleted := false
			deleteCitizenChatImage = func(_ context.Context, publicID string, reportID uint) error {
				if publicID != syntheticChatAssetID || reportID != 41 {
					t.Fatal("cleanup targeted another asset")
				}
				deleted = true
				return nil
			}
			mock.ExpectQuery(chatReportQuery).WillReturnRows(chatReportRows(41, "desa", 0))
			if !test.uploadFails {
				mock.ExpectBegin()
				mock.ExpectExec(`INSERT INTO .riwayat_chat. `).WillReturnResult(sqlmock.NewResult(9, 1))
				mock.ExpectExec(`INSERT INTO .riwayat_chat_lampiran_warga.`).WillReturnError(errors.New("synthetic DB error"))
				mock.ExpectRollback()
				query := mock.ExpectQuery(`SELECT count\(\*\) FROM .riwayat_chat_lampiran_warga. WHERE public_id = \?`).WithArgs(syntheticChatAssetID)
				if test.countFails {
					query.WillReturnError(errors.New("synthetic DB error"))
				} else {
					query.WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(test.linkCount))
				}
			}
			body, contentType := citizenChatForm(t, "test", syntheticChatPNG)
			response := chatTestRequest(chatTestRouter(models.RoleWarga, 7), "POST", "/laporan/41/chat", body, contentType)
			if response.Code != 500 || deleted != test.deleteExpected || strings.Contains(response.Body.String(), "synthetic") {
				t.Fatalf("failure status %d, cleanup %v", response.Code, deleted)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCitizenChatImageUsesReportAndCountyAuthorization(t *testing.T) {
	mock := chatTestDB(t)
	original := readCitizenChatImage
	t.Cleanup(func() { readCitizenChatImage = original })
	storageReads := 0
	readCitizenChatImage = func(_ context.Context, id, format, mime string, report uint) ([]byte, error) {
		storageReads++
		if id != syntheticChatAssetID || format != "png" || mime != "image/png" || report != 41 {
			t.Fatal("unexpected asset")
		}
		return syntheticChatPNG, nil
	}
	for _, test := range []struct {
		role    models.UserRole
		user    uint
		allowed bool
	}{
		{models.RoleWarga, 7, true}, {models.RoleWarga, 8, false},
		{models.RoleAdminPu, 4, true}, {models.RoleAdminPu, 5, false},
	} {
		mock.ExpectQuery(legacyChatQuery).WillReturnRows(
			sqlmock.NewRows([]string{"id", "laporan_kerusakan_id", "user_id"}).AddRow(9, 41, 7))
		mock.ExpectQuery(`SELECT .* FROM .laporan_kerusakan.`).WillReturnRows(chatReportRows(41, "kabupaten", 5))
		if test.role == models.RoleAdminPu {
			rows := sqlmock.NewRows([]string{"id"})
			if test.allowed {
				rows.AddRow(41)
			}
			mock.ExpectQuery(`SELECT .*EXISTS .*FROM admin_pu_chat_wilayah.*grant_row.wilayah_id = laporan_kerusakan.wilayah_id`).
				WithArgs("kabupaten", test.user, string(models.RoleAdminPu), 41, 1).WillReturnRows(rows)
		}
		if test.allowed {
			mock.ExpectQuery(citizenChatImageQuery).WillReturnRows(
				sqlmock.NewRows([]string{"chat_id", "public_id", "format", "mime_type"}).AddRow(9, syntheticChatAssetID, "png", "image/png"))
		}
		response := chatTestRequest(chatTestRouter(test.role, test.user), "GET", "/chat/attachments/9?wilayah_id=5", nil, "")
		if test.allowed {
			if response.Code != http.StatusOK || !bytes.Equal(response.Body.Bytes(), syntheticChatPNG) ||
				response.Header().Get("Content-Type") != "image/png" || response.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("authorized attachment: HTTP %d", response.Code)
			}
		} else if response.Code != http.StatusForbidden {
			t.Fatalf("unauthorized attachment: HTTP %d", response.Code)
		}
	}
	if storageReads != 2 {
		t.Fatalf("unauthorized request reached storage: %d reads", storageReads)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCitizenChatImageDownloadErrors(t *testing.T) {
	for _, test := range []struct {
		name          string
		missingRecord bool
		providerError error
		wantStatus    int
	}{
		{name: "no metadata", missingRecord: true, wantStatus: 404},
		{name: "asset missing at provider", providerError: utils.PrivateChatUpstreamStatus(404), wantStatus: 404},
		{name: "invalid provider signature", providerError: utils.PrivateChatUpstreamStatus(401), wantStatus: 502},
		{name: "provider unavailable", providerError: utils.PrivateChatUpstreamStatus(503), wantStatus: 502},
		{name: "provider timeout response", providerError: utils.PrivateChatUpstreamStatus(504), wantStatus: 504},
		{name: "network timeout", providerError: context.DeadlineExceeded, wantStatus: 504},
		{name: "unexpected provider error", providerError: errors.New("synthetic private detail"), wantStatus: 502},
	} {
		t.Run(test.name, func(t *testing.T) {
			mock := chatTestDB(t)
			original := readCitizenChatImage
			t.Cleanup(func() { readCitizenChatImage = original })
			readCitizenChatImage = func(context.Context, string, string, string, uint) ([]byte, error) {
				if test.missingRecord {
					t.Fatal("missing metadata reached storage")
				}
				return nil, test.providerError
			}
			mock.ExpectQuery(legacyChatQuery).WillReturnRows(
				sqlmock.NewRows([]string{"id", "laporan_kerusakan_id", "user_id"}).AddRow(9, 41, 7))
			mock.ExpectQuery(`SELECT .* FROM .laporan_kerusakan.`).WillReturnRows(chatReportRows(41, "desa", 5))
			metadata := sqlmock.NewRows([]string{"chat_id", "public_id", "format", "mime_type"})
			if !test.missingRecord {
				metadata.AddRow(9, syntheticChatAssetID, "png", "image/png")
			}
			mock.ExpectQuery(citizenChatImageQuery).WillReturnRows(metadata)

			response := chatTestRequest(chatTestRouter(models.RoleWarga, 7), "GET", "/chat/attachments/9", nil, "")
			if response.Code != test.wantStatus || strings.Contains(response.Body.String(), "synthetic private detail") ||
				!strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("wanted safe JSON HTTP %d, got %d", test.wantStatus, response.Code)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
