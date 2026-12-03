package superadmin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend-jalan-rusak/config"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestManagedUserIDContract(t *testing.T) {
	connection, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: connection, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing: true, SkipDefaultTransaction: true,
		NamingStrategy: schema.NamingStrategy{SingularTable: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	previousDB := config.DB
	config.DB = db
	t.Cleanup(func() { config.DB = previousDB })

	r := gin.New()
	r.GET("/users", GetAllUsers)
	r.GET("/users/:id", ShowUser)
	r.PUT("/users/:id", UpdateUser)
	r.DELETE("/users/:id", DeleteUser)

	const id = 42
	const userPath = "/users/42"
	rows := func(name string) *sqlmock.Rows {
		return sqlmock.NewRows([]string{"id", "name", "email", "role", "token_version"}).
			AddRow(id, name, "admin@example.invalid", "admin_pu", 1)
	}
	request := func(method, path, body string, status int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		var response struct{ Data map[string]any }
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Data
	}
	assertUser := func(user map[string]any, name string) {
		t.Helper()
		if user["id"] != float64(id) || user["name"] != name {
			t.Fatalf("unexpected user response: %v", user)
		}
		for _, field := range []string{"ID", "password", "token_version"} {
			if _, found := user[field]; found {
				t.Errorf("unexpected response field %q", field)
			}
		}
	}

	mock.ExpectQuery("SELECT count\\(\\*\\) FROM .user.").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery("SELECT id, created_at, updated_at.*FROM .user.").WillReturnRows(rows("Admin test"))
	list := request(http.MethodGet, "/users", "", http.StatusOK)
	items, ok := list["users"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("expected one listed user, got %v", list)
	}
	assertUser(items[0].(map[string]any), "Admin test")

	const selectUser = "SELECT .*FROM .user. WHERE .*id. = \\?"
	mock.ExpectQuery(selectUser).WithArgs(id, 1).WillReturnRows(rows("Admin test"))
	mock.ExpectExec("UPDATE .user. SET .* WHERE .*id. = \\?").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(selectUser).WithArgs(id, id, 1).WillReturnRows(rows("Admin updated"))
	assertUser(request(http.MethodPut, userPath, `{"name":"Admin updated"}`, http.StatusOK), "Admin updated")

	mock.ExpectQuery(selectUser).WithArgs(id, 1).WillReturnRows(rows("Admin updated"))
	mock.ExpectExec("UPDATE .user. SET .deleted_at.=\\? WHERE .*id. = \\?").
		WithArgs(sqlmock.AnyArg(), id).WillReturnResult(sqlmock.NewResult(0, 1))
	request(http.MethodDelete, userPath, "", http.StatusOK)

	mock.ExpectQuery(selectUser).WithArgs(id, 1).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	request(http.MethodGet, userPath, "", http.StatusNotFound)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
