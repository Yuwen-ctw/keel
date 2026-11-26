package server_test

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"keel/internal/auth"
	"keel/internal/auth/authtest"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func do(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var b struct{ Error struct{ Code string } }
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("not json: %q", rec.Body.String())
	}
	return b.Error.Code
}

func TestServer(t *testing.T) {
	h := server.New(testdb.New(t), authtest.Verifier{})

	if rec := do(h, "GET", "/healthz", ""); rec.Code != 200 {
		t.Errorf("healthz = %d", rec.Code)
	}
	rec := do(h, "GET", "/v1/ping", "")
	if rec.Code != 401 || errCode(t, rec) != "unauthorized" {
		t.Errorf("ping no token = %d %s", rec.Code, rec.Body)
	}
	for _, c := range [][2]string{{"GET", "/nope"}, {"POST", "/healthz"}, {"GET", "/v1/nope"}} {
		rec := do(h, c[0], c[1], "test:alice")
		if rec.Code != 404 || errCode(t, rec) != "not_found" {
			t.Errorf("%v = %d %s", c, rec.Code, rec.Body)
		}
	}
}

func TestLogging_RecordsRoutePattern(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(log.Writer())
	h := server.New(testdb.New(t), authtest.Verifier{})
	if rec := do(h, "GET", "/v1/ping", "test:alice"); rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	if !strings.Contains(buf.String(), "GET GET /v1/ping 200") {
		t.Fatalf("log = %q", buf.String())
	}
}

func TestVersion_Public(t *testing.T) {
	h := server.New(testdb.New(t), authtest.Verifier{})
	rec := do(h, "GET", "/v1/version", "")
	if rec.Code != 200 {
		t.Fatalf("version = %d %s", rec.Code, rec.Body)
	}
	var b map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("not json: %q", rec.Body.String())
	}
	for _, k := range []string{"commit", "built_at"} {
		if _, ok := b[k]; !ok {
			t.Errorf("缺少 %s：%v", k, b)
		}
	}
}

func TestServer_AuthConfigIsPublic(t *testing.T) {
	h := server.New(testdb.New(t), authtest.Verifier{}, server.WithAuthConfig(auth.Config{ProjectID: "p", APIKey: "k", GoogleClientID: "c"}))
	rec := do(h, "GET", "/v1/auth/config", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"projectId":"p"`) {
		t.Errorf("auth config = %d %s", rec.Code, rec.Body)
	}
}
