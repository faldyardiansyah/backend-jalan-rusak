package config

import "testing"

func TestStartupDevelopmentSeederGuard(t *testing.T) {
	cases := []struct {
		name   string
		appEnv string
		flag   string
		allow  bool
	}{
		{name: "development enabled", appEnv: "development", flag: "true", allow: true},
		{name: "development disabled", appEnv: "development", flag: "false"},
		{name: "development without opt-in", appEnv: "development"},
		{name: "production", appEnv: "production", flag: "true"},
		{name: "staging", appEnv: "staging", flag: "true"},
		{name: "missing mode with opt-in", flag: "true"},
		{name: "misspelled mode", appEnv: "developement", flag: "true"},
		{name: "missing mode with opt-out", flag: "false"},
		{name: "defaults"},
		{name: "invalid opt-in value", appEnv: "development", flag: "TRUE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("APP_ENV", tc.appEnv)
			t.Setenv("SEED_DEV_DATA", tc.flag)
			calls := 0
			// This callback represents all startup seeder work, including DB access.
			runDevelopmentSeeders(func() { calls++ })
			if tc.allow && calls != 1 || !tc.allow && calls != 0 {
				t.Fatalf("startup invoked seeders %d times, allowed=%t", calls, tc.allow)
			}
		})
	}
}
