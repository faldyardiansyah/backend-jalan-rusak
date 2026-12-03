package controllers

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"backend-jalan-rusak/config"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

const (
	otpFixtureEmail = "fixture@example.test"
	otpFixtureCode  = "345678"
	otpFixturePW    = "synthetic-password"
	otpFixtureIP    = "192.0.2.10"
	otpLookupSQL    = "SELECT .* FROM .user. WHERE .*email = "
	otpCountSQL     = "SELECT count.* FROM .user. WHERE email = "
	otpUpdateSQL    = "UPDATE .user. SET .password.=.*,.*.token_version.=token_version [+] 1.* WHERE .*id = .*AND email = .*AND token_version = .*deleted_at.*IS NULL"
)

var otpCodePattern = regexp.MustCompile(`\b[0-9]{6}\b`)

func otpTestSetup(t *testing.T) sqlmock.Sqlmock {
	t.Helper()
	connection, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: connection, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing: true,
		NamingStrategy:       schema.NamingStrategy{SingularTable: true},
		Logger:               logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	oldDB, oldRegister, oldReset := config.DB, registerOTPs, resetOTPs
	config.DB = db
	registerOTPs = newOTPFlow(oldRegister.subject, oldRegister.purpose, false)
	resetOTPs = newOTPFlow(oldReset.subject, oldReset.purpose, true)
	unexpectedDelivery := func(_, _, _ string) bool {
		t.Error("unexpected SMTP delivery attempt")
		return false
	}
	registerOTPs.sendEmail = unexpectedDelivery
	resetOTPs.sendEmail = unexpectedDelivery
	t.Cleanup(func() {
		otpWaitForDelivery(t, registerOTPs)
		otpWaitForDelivery(t, resetOTPs)
		config.DB, registerOTPs, resetOTPs = oldDB, oldRegister, oldReset
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("database expectations were not met: %v", err)
		}
	})
	return mock
}

func otpWaitForDelivery(t *testing.T, flow *otpFlow) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(flow.deliveries) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("OTP delivery did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

func otpRequest(handler gin.HandlerFunc, body, ip string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/otp-test", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("X-Forwarded-For", "198.51.100.123")
	c.Request.RemoteAddr = ip + ":1234"
	handler(c)
	return response
}

func otpExpectStatus(t *testing.T, response *httptest.ResponseRecorder, expected int) {
	t.Helper()
	if response.Code != expected {
		t.Fatalf("expected HTTP %d, got HTTP %d", expected, response.Code)
	}
	if strings.Contains(response.Body.String(), "dev_otp") || strings.Contains(response.Body.String(), otpFixtureCode) {
		t.Fatal("response exposed an OTP")
	}
}

func otpSeed(flow *otpFlow, expires time.Time) {
	flow.entries[otpFixtureEmail] = otpEntry{
		code: otpFixtureCode, account: otpAccount{id: 42, tokenVersion: 3}, expiresAt: expires,
	}
}

func otpCaptchaJSON(id string) string {
	captchaMu.Lock()
	captchaStore[id] = captchaEntry{answer: "8", expiresAt: time.Now().Add(time.Minute)}
	captchaMu.Unlock()
	return fmt.Sprintf(`"captcha_id":%q,"captcha_answer":"8"`, id)
}

func otpRegisterJSON(id, code string) string {
	return fmt.Sprintf(`{"name":"OTP Fixture","email":"Fixture@example.test","password":%q,"otp":%q,%s}`,
		otpFixturePW, code, otpCaptchaJSON(id))
}

func otpResetJSON(code string) string {
	return fmt.Sprintf(`{"email":%q,"otp":%q,"new_password":%q}`, otpFixtureEmail, code, otpFixturePW)
}

func otpEmailJSON(email string) string {
	return fmt.Sprintf(`{"email":%q}`, email)
}

func otpLookup(mock sqlmock.Sqlmock, email string) *sqlmock.ExpectedQuery {
	return mock.ExpectQuery(otpLookupSQL).WithArgs(email, 1)
}

type otpPasswordHash struct{}

func (otpPasswordHash) Match(value driver.Value) bool {
	hash, ok := value.(string)
	return ok && bcrypt.CompareHashAndPassword([]byte(hash), []byte(otpFixturePW)) == nil
}

func otpExpectRegistration(mock sqlmock.Sqlmock) *sqlmock.ExpectedExec {
	mock.ExpectQuery(otpCountSQL).WithArgs(otpFixtureEmail).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectBegin()
	return mock.ExpectExec("INSERT INTO .user.").WithArgs(
		sqlmock.AnyArg(), sqlmock.AnyArg(), nil, "OTP Fixture", otpFixtureEmail, otpPasswordHash{},
		"warga", "", nil, nil, sqlmock.AnyArg(), sqlmock.AnyArg(), 1,
	)
}

func otpExpectReset(mock sqlmock.Sqlmock) *sqlmock.ExpectedExec {
	mock.ExpectBegin()
	return mock.ExpectExec(otpUpdateSQL).WithArgs(
		otpPasswordHash{}, sqlmock.AnyArg(), sqlmock.AnyArg(), 42, otpFixtureEmail, 3,
	)
}

func TestOTPRegistrationRejectsMissingWrongExpiredAndUnissued(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		expires    time.Duration
	}{
		{name: "missing", expires: time.Minute},
		{name: "wrong", code: "222222", expires: time.Minute},
		{name: "expired", code: otpFixtureCode, expires: -time.Minute},
		{name: "unissued", code: otpFixtureCode},
	} {
		t.Run(tc.name, func(t *testing.T) {
			otpTestSetup(t)
			if tc.expires != 0 {
				otpSeed(registerOTPs, time.Now().Add(tc.expires))
			}
			body := otpRegisterJSON(t.Name(), tc.code)
			if tc.name == "missing" {
				body = strings.Replace(body, `"otp":"",`, "", 1)
			}
			otpExpectStatus(t, otpRequest(Register, body, otpFixtureIP), http.StatusBadRequest)
		})
	}
}

func TestOTPRegistrationDeliveryAndRetryAfterDatabaseFailure(t *testing.T) {
	mock := otpTestSetup(t)
	otpLookup(mock, otpFixtureEmail).WillReturnRows(sqlmock.NewRows([]string{"id", "email"}))

	delivered := make(chan string, 1)
	registerOTPs.sendEmail = func(email, subject, body string) bool {
		if email != otpFixtureEmail || subject != registerOTPs.subject {
			t.Error("unexpected recipient or subject")
		}
		delivered <- otpCodePattern.FindString(body)
		return true
	}
	send := otpRequest(SendRegisterOTP, fmt.Sprintf(`{"email":%q,%s}`, otpFixtureEmail, otpCaptchaJSON(t.Name())), otpFixtureIP)
	otpExpectStatus(t, send, http.StatusOK)
	otpWaitForDelivery(t, registerOTPs)
	var code string
	select {
	case code = <-delivered:
	default:
		t.Fatal("registration email was not sent")
	}
	if code == "" || strings.Contains(send.Body.String(), code) {
		t.Fatal("OTP was missing from email or exposed in the response")
	}

	otpExpectRegistration(mock).WillReturnError(errors.New("synthetic database error"))
	mock.ExpectRollback()
	otpExpectRegistration(mock).WillReturnResult(sqlmock.NewResult(42, 1))
	mock.ExpectCommit()
	otpExpectStatus(t, otpRequest(Register, otpRegisterJSON(t.Name(), code), otpFixtureIP), http.StatusBadRequest)
	otpExpectStatus(t, otpRequest(Register, otpRegisterJSON(t.Name(), code), otpFixtureIP), http.StatusCreated)
	otpExpectStatus(t, otpRequest(Register, otpRegisterJSON(t.Name(), code), otpFixtureIP), http.StatusBadRequest)
}

func TestOTPResetRequestsAreGenericAndSMTPFailureFailsClosed(t *testing.T) {
	mock := otpTestSetup(t)
	otpLookup(mock, "absent@example.test").WillReturnRows(sqlmock.NewRows([]string{"id", "email"}))
	missing := otpRequest(RequestPasswordReset, otpEmailJSON("absent@example.test"), otpFixtureIP)
	otpWaitForDelivery(t, resetOTPs)

	otpLookup(mock, "offline@example.test").WillReturnError(errors.New("synthetic database error"))
	offline := otpRequest(RequestPasswordReset, otpEmailJSON("offline@example.test"), otpFixtureIP)
	otpWaitForDelivery(t, resetOTPs)

	otpLookup(mock, "different@example.test").
		WillReturnRows(sqlmock.NewRows([]string{"id", "email"}).AddRow(42, "différent@example.test"))
	alias := otpRequest(RequestPasswordReset, otpEmailJSON("different@example.test"), otpFixtureIP)
	otpWaitForDelivery(t, resetOTPs)

	attempted := make(chan string, 1)
	resetOTPs.sendEmail = func(email, subject, body string) bool {
		attempted <- otpCodePattern.FindString(body)
		return false
	}
	otpLookup(mock, otpFixtureEmail).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email"}).AddRow(42, otpFixtureEmail))
	failed := otpRequest(RequestPasswordReset, otpEmailJSON(otpFixtureEmail), otpFixtureIP)
	otpWaitForDelivery(t, resetOTPs)

	for _, response := range []*httptest.ResponseRecorder{missing, offline, alias, failed} {
		otpExpectStatus(t, response, http.StatusOK)
		if response.Body.String() != missing.Body.String() {
			t.Fatal("response varied by account status or delivery result")
		}
	}
	var attemptedCode string
	select {
	case attemptedCode = <-attempted:
	default:
		t.Fatal("SMTP delivery was not attempted")
	}
	if attemptedCode == "" || strings.Contains(failed.Body.String(), attemptedCode) {
		t.Fatal("OTP was missing from the delivery attempt or exposed in the response")
	}
	otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(attemptedCode), otpFixtureIP), http.StatusBadRequest)
}

func TestOTPResetBecomesUsableAfterDelivery(t *testing.T) {
	mock := otpTestSetup(t)
	storedEmail := "Fixture@example.test"
	otpLookup(mock, otpFixtureEmail).WillReturnRows(sqlmock.NewRows([]string{"id", "email", "token_version"}).AddRow(42, storedEmail, 3))
	mail := make(chan string, 1)
	accept := make(chan struct{})
	accepted := false
	resetOTPs.sendEmail = func(email, subject, body string) bool {
		if email != storedEmail || subject != resetOTPs.subject {
			t.Error("reset delivery did not use the stored email and reset subject")
		}
		mail <- otpCodePattern.FindString(body)
		<-accept
		return true
	}
	defer func() {
		if !accepted {
			close(accept)
		}
	}()

	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- otpRequest(RequestPasswordReset, otpEmailJSON(otpFixtureEmail), otpFixtureIP) }()
	var sent *httptest.ResponseRecorder
	select {
	case sent = <-response:
	case <-time.After(2 * time.Second):
		t.Fatal("reset response waited for SMTP")
	}
	otpExpectStatus(t, sent, http.StatusOK)
	var code string
	select {
	case code = <-mail:
	case <-time.After(2 * time.Second):
		t.Fatal("reset delivery did not start")
	}
	if code == "" || strings.Contains(sent.Body.String(), code) {
		t.Fatal("OTP was missing from email or exposed in the response")
	}
	otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(code), otpFixtureIP), http.StatusBadRequest)
	close(accept)
	accepted = true
	otpWaitForDelivery(t, resetOTPs)

	otpExpectReset(mock).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(code), otpFixtureIP), http.StatusOK)
	otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(code), otpFixtureIP), http.StatusBadRequest)
}

func TestOTPFailedResendKeepsExistingCode(t *testing.T) {
	mock := otpTestSetup(t)
	t.Setenv("SMTP_HOST", "")
	resetOTPs.sendEmail = sendOTPEmail
	otpSeed(resetOTPs, time.Now().Add(time.Minute))
	otpLookup(mock, otpFixtureEmail).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email"}).AddRow(42, otpFixtureEmail))
	otpExpectStatus(t, otpRequest(RequestPasswordReset, otpEmailJSON(otpFixtureEmail), otpFixtureIP), http.StatusOK)
	otpWaitForDelivery(t, resetOTPs)

	otpExpectReset(mock).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(otpFixtureCode), otpFixtureIP), http.StatusOK)
}

func TestOTPResetPersistsBeforeConsumption(t *testing.T) {
	mock := otpTestSetup(t)
	otpSeed(resetOTPs, time.Now().Add(time.Minute))

	otpExpectReset(mock).WillReturnError(errors.New("synthetic database error"))
	mock.ExpectRollback()
	otpExpectReset(mock).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()
	otpExpectReset(mock).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit().WillReturnError(errors.New("synthetic commit error"))
	otpExpectReset(mock).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON("222222"), otpFixtureIP), http.StatusBadRequest)
	for _, status := range []int{500, 500, 500, 200, 400} {
		otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(otpFixtureCode), otpFixtureIP), status)
	}
}

func TestOTPResetRejectsExpiration(t *testing.T) {
	otpTestSetup(t)
	otpSeed(resetOTPs, time.Now().Add(-time.Second))
	otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(otpFixtureCode), otpFixtureIP), http.StatusBadRequest)
}

func TestOTPResetCannotWriteAgainAfterLosingCommitAcknowledgement(t *testing.T) {
	mock := otpTestSetup(t)
	otpSeed(resetOTPs, time.Now().Add(time.Minute))
	otpExpectReset(mock).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit().WillReturnError(errors.New("synthetic lost acknowledgement"))
	// The committed update advanced the token version, so the same OTP matches no rows.
	otpExpectReset(mock).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()
	otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(otpFixtureCode), otpFixtureIP), http.StatusInternalServerError)
	otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(otpFixtureCode), otpFixtureIP), http.StatusInternalServerError)
}

func TestOTPConcurrentVerificationDoesNotExhaustCodeAfterFailedWrite(t *testing.T) {
	otpTestSetup(t)
	otpSeed(resetOTPs, time.Now().Add(time.Minute))
	_, finish, err := resetOTPs.verify(otpFixtureEmail, otpFixtureCode, otpFixtureIP)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= otpFailuresPerEmail; i++ {
		otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(otpFixtureCode), otpFixtureIP), http.StatusBadRequest)
	}
	finish(false)
	_, retryFinish, err := resetOTPs.verify(otpFixtureEmail, otpFixtureCode, otpFixtureIP)
	if err != nil {
		t.Fatal("OTP could not be retried after a failed write")
	}
	retryFinish(true)
}

func TestOTPSendLimitsByNormalizedEmailAndPeerIP(t *testing.T) {
	otpTestSetup(t)
	config.DB = nil
	for i := 0; i < otpSendsPerEmail; i++ {
		ip := fmt.Sprintf("192.0.2.%d", i+30)
		otpExpectStatus(t, otpRequest(RequestPasswordReset, otpEmailJSON("Fixture@example.test"), ip), http.StatusOK)
	}
	otpExpectStatus(t, otpRequest(RequestPasswordReset, otpEmailJSON(otpFixtureEmail), otpFixtureIP), http.StatusTooManyRequests)
	for i := 0; i < otpSendsPerIP; i++ {
		email := fmt.Sprintf("different-%d@example.test", i)
		otpExpectStatus(t, otpRequest(RequestPasswordReset, otpEmailJSON(email), "192.0.2.99"), http.StatusOK)
	}
	otpExpectStatus(t, otpRequest(RequestPasswordReset, otpEmailJSON("new@example.test"), "192.0.2.99"), http.StatusTooManyRequests)
}

func TestOTPVerificationBruteForceLimits(t *testing.T) {
	for _, issued := range []bool{false, true} {
		t.Run(fmt.Sprintf("issued=%t", issued), func(t *testing.T) {
			otpTestSetup(t)
			if issued {
				otpSeed(resetOTPs, time.Now().Add(time.Minute))
			}
			for i := 0; i < otpFailuresPerEmail; i++ {
				ip := fmt.Sprintf("192.0.2.%d", i+30)
				otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON("222222"), ip), http.StatusBadRequest)
			}
			otpExpectStatus(t, otpRequest(ResetPassword, otpResetJSON(otpFixtureCode), otpFixtureIP), http.StatusTooManyRequests)
		})
	}
	t.Run("peer IP across emails", func(t *testing.T) {
		otpTestSetup(t)
		for i := 0; i <= otpAttemptsPerIP; i++ {
			email := fmt.Sprintf("different-%d@example.test", i)
			body := strings.Replace(otpResetJSON("222222"), otpFixtureEmail, email, 1)
			expected := http.StatusBadRequest
			if i == otpAttemptsPerIP {
				expected = http.StatusTooManyRequests
			}
			otpExpectStatus(t, otpRequest(ResetPassword, body, otpFixtureIP), expected)
		}
	})
}

func TestOTPConcurrentUseAllowsOnlyOneWrite(t *testing.T) {
	for _, registration := range []bool{true, false} {
		t.Run(fmt.Sprintf("registration=%t", registration), func(t *testing.T) {
			mock := otpTestSetup(t)
			started, release := make(chan struct{}), make(chan struct{})
			blockWrite := func(_ *gorm.DB) {
				close(started)
				<-release
			}

			handler, body := ResetPassword, otpResetJSON(otpFixtureCode)
			success := http.StatusOK
			if registration {
				otpSeed(registerOTPs, time.Now().Add(time.Minute))
				otpExpectRegistration(mock).WillReturnResult(sqlmock.NewResult(42, 1))
				if err := config.DB.Callback().Create().Before("gorm:create").Register("test:hold_otp_write", blockWrite); err != nil {
					t.Fatal(err)
				}
				handler, body, success = Register, otpRegisterJSON("concurrent-first", otpFixtureCode), http.StatusCreated
			} else {
				otpSeed(resetOTPs, time.Now().Add(time.Minute))
				otpExpectReset(mock).WillReturnResult(sqlmock.NewResult(0, 1))
				if err := config.DB.Callback().Update().Before("gorm:update").Register("test:hold_otp_write", blockWrite); err != nil {
					t.Fatal(err)
				}
			}
			mock.ExpectCommit()

			first := make(chan *httptest.ResponseRecorder, 1)
			go func() { first <- otpRequest(handler, body, otpFixtureIP) }()
			defer func() {
				close(release)
				otpExpectStatus(t, <-first, success)
			}()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("first OTP request did not reach the write")
			}

			second := otpResetJSON(otpFixtureCode)
			if registration {
				second = otpRegisterJSON("concurrent-second", otpFixtureCode)
			}
			otpExpectStatus(t, otpRequest(handler, second, otpFixtureIP), http.StatusBadRequest)
		})
	}
}
