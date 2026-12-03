package controllers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"backend-jalan-rusak/config"
	"backend-jalan-rusak/utils"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestDeleteAvatarUnlinksBeforeDeletingProviderAsset(t *testing.T) {
	for _, tc := range []struct {
		name        string
		updateError error
		status      int
	}{
		{"database failure preserves asset", errors.New("synthetic database error"), http.StatusInternalServerError},
		{"successful unlink removes owned asset", nil, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: conn, SkipInitializeWithVersion: true}), &gorm.Config{
				DisableAutomaticPing: true, SkipDefaultTransaction: true,
				NamingStrategy: schema.NamingStrategy{SingularTable: true},
			})
			if err != nil {
				t.Fatal(err)
			}
			originalDB, originalDelete := config.DB, AvatarDeleter
			t.Cleanup(func() { config.DB, AvatarDeleter = originalDB, originalDelete })
			config.DB = db
			const avatar = "https://media.example.invalid/synthetic.png"
			calls := 0
			AvatarDeleter = func(url string, scope utils.MediaScope) error {
				calls++
				if url != avatar || scope != (utils.MediaScope{Purpose: utils.ProfileAvatar, Owner: 7}) {
					t.Error("provider deletion received the wrong avatar or owner")
				}
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Error("provider deletion ran before the database update")
				}
				return nil
			}
			mock.ExpectQuery("SELECT .*FROM .user.").WithArgs(7, 1).
				WillReturnRows(sqlmock.NewRows([]string{"id", "avatar_url", "profile_photo"}).AddRow(7, avatar, avatar))
			update := mock.ExpectExec("UPDATE .user. SET .*COALESCE\\(avatar_url")
			if tc.updateError == nil {
				update.WillReturnResult(sqlmock.NewResult(0, 1))
			} else {
				update.WillReturnError(tc.updateError)
			}
			r := gin.New()
			r.DELETE("/avatar", func(c *gin.Context) {
				c.Set("user_id", uint(7))
				DeleteAvatar(c)
			})
			recorder := httptest.NewRecorder()
			r.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/avatar", nil))
			if recorder.Code != tc.status || (calls == 1) != (tc.updateError == nil) {
				t.Fatalf("status=%d provider calls=%d", recorder.Code, calls)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
