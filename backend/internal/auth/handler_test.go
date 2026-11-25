package auth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"keel/internal/auth"
)

func serveConfig(t *testing.T, cfg auth.Config) (string, map[string]string) {
	t.Helper()
	rec := httptest.NewRecorder()
	auth.ConfigHandler(cfg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/auth/config", nil))
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return rec.Body.String(), m
}

func TestConfigHandler_OmitsAllowlistAndEmulatorWhenUnset(t *testing.T) {
	allowed, err := auth.ParseAllowlist("secret@example.com")
	if err != nil {
		t.Fatal(err)
	}
	body, m := serveConfig(t, auth.Config{ProjectID: "p", APIKey: "k", GoogleClientID: "c", Allowed: allowed})
	if len(m) != 3 || m["projectId"] != "p" || m["apiKey"] != "k" || m["googleClientId"] != "c" {
		t.Errorf("body = %s", body)
	}
	if strings.Contains(body, "secret@example.com") {
		t.Errorf("leaks allowlist: %s", body)
	}
}

func TestConfigHandler_IncludesEmulatorHost(t *testing.T) {
	_, m := serveConfig(t, auth.Config{ProjectID: "p", EmulatorHost: "localhost:9099"})
	if m["emulatorHost"] != "localhost:9099" {
		t.Errorf("emulatorHost = %q", m["emulatorHost"])
	}
}
