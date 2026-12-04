package config

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"
)

func TestStartupDevelopmentSeederGuard(t *testing.T) {
	password := rand.Text()
	callbackError := errors.New("seeding callback failed")
	cases := []struct {
		name     string
		mode     string
		flag     string
		password string
		run      bool
		fail     bool
	}{
		{name: "configured development", mode: "development", flag: "true", password: password, run: true},
		{name: "missing password", mode: "development", flag: "true", fail: true},
		{name: "rejected password", mode: "development", flag: "true", password: strings.Repeat("x", 73), fail: true},
		{name: "opt-out", mode: "development", flag: "false", password: password},
		{name: "production", mode: "production", flag: "true", password: password},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("APP_ENV", tc.mode)
			t.Setenv("SEED_DEV_DATA", tc.flag)
			t.Setenv("SEED_DEV_PASSWORD", tc.password)
			called := false
			err := runDevelopmentSeeders(func() error {
				called = true
				return callbackError
			})
			if called != tc.run || (err != nil) != (tc.fail || tc.run) {
				t.Fatal("unexpected startup seeder outcome")
			}
			if tc.run && !errors.Is(err, callbackError) {
				t.Fatal("startup did not propagate the seeder error")
			}
			if tc.fail && !strings.Contains(err.Error(), "SEED_DEV_PASSWORD") {
				t.Fatal("startup did not report the missing or invalid configuration")
			}
		})
	}
}
