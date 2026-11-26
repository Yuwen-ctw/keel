package auth

import (
	"strings"
	"testing"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestConfigFromEnv_RequiresAllowedEmails(t *testing.T) {
	_, err := ConfigFromEnv(envOf(map[string]string{
		"FIREBASE_PROJECT_ID": "p", "KEEL_FIREBASE_API_KEY": "k", "KEEL_GOOGLE_CLIENT_ID": "c",
	}))
	if err == nil || !strings.Contains(err.Error(), "KEEL_ALLOWED_EMAILS") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigFromEnv_RequiresProjectID(t *testing.T) {
	_, err := ConfigFromEnv(envOf(map[string]string{
		"KEEL_ALLOWED_EMAILS": "a@b.com", "KEEL_FIREBASE_API_KEY": "k", "KEEL_GOOGLE_CLIENT_ID": "c",
	}))
	if err == nil || !strings.Contains(err.Error(), "FIREBASE_PROJECT_ID") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigFromEnv_RequiresWebConfigWithoutEmulator(t *testing.T) {
	base := map[string]string{"FIREBASE_PROJECT_ID": "p", "KEEL_ALLOWED_EMAILS": "a@b.com"}
	if _, err := ConfigFromEnv(envOf(base)); err == nil {
		t.Fatal("want error without api key and client id")
	}
	withKey := map[string]string{"FIREBASE_PROJECT_ID": "p", "KEEL_ALLOWED_EMAILS": "a@b.com", "KEEL_FIREBASE_API_KEY": "k"}
	_, err := ConfigFromEnv(envOf(withKey))
	if err == nil || !strings.Contains(err.Error(), "KEEL_GOOGLE_CLIENT_ID") {
		t.Fatalf("err = %v", err)
	}
	withClient := map[string]string{"FIREBASE_PROJECT_ID": "p", "KEEL_ALLOWED_EMAILS": "a@b.com", "KEEL_GOOGLE_CLIENT_ID": "c"}
	_, err = ConfigFromEnv(envOf(withClient))
	if err == nil || !strings.Contains(err.Error(), "KEEL_FIREBASE_API_KEY") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigFromEnv_EmulatorNeedsNoWebConfig(t *testing.T) {
	cfg, err := ConfigFromEnv(envOf(map[string]string{
		"FIREBASE_PROJECT_ID": "demo-p", "KEEL_ALLOWED_EMAILS": "a@b.com", "FIREBASE_AUTH_EMULATOR_HOST": "localhost:9099",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectID != "demo-p" || cfg.EmulatorHost != "localhost:9099" {
		t.Fatalf("cfg = %+v", cfg)
	}
	if !cfg.Allowed.Allows(Identity{Email: "a@b.com", EmailVerified: true}) {
		t.Fatal("allowlist not parsed")
	}
}

func TestConfigFromEnv_RefusesEmulatorOnCloudRun(t *testing.T) {
	_, err := ConfigFromEnv(envOf(map[string]string{
		"FIREBASE_PROJECT_ID": "demo-p", "KEEL_ALLOWED_EMAILS": "a@b.com",
		"FIREBASE_AUTH_EMULATOR_HOST": "localhost:9099", "K_SERVICE": "keel-api",
	}))
	if err == nil || !strings.Contains(err.Error(), "FIREBASE_AUTH_EMULATOR_HOST") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigFromEnv_EmulatorRequiresDemoProject(t *testing.T) {
	_, err := ConfigFromEnv(envOf(map[string]string{
		"FIREBASE_PROJECT_ID": "keel-prod", "KEEL_ALLOWED_EMAILS": "a@b.com", "FIREBASE_AUTH_EMULATOR_HOST": "localhost:9099",
		"KEEL_FIREBASE_API_KEY": "k", "KEEL_GOOGLE_CLIENT_ID": "c",
	}))
	if err == nil || !strings.Contains(err.Error(), "demo-") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigFromEnv_NonDemoProjectAllowedWithoutEmulator(t *testing.T) {
	cfg, err := ConfigFromEnv(envOf(map[string]string{
		"FIREBASE_PROJECT_ID": "keel-prod", "KEEL_ALLOWED_EMAILS": "a@b.com",
		"KEEL_FIREBASE_API_KEY": "k", "KEEL_GOOGLE_CLIENT_ID": "c",
	}))
	if err != nil || cfg.ProjectID != "keel-prod" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
}
