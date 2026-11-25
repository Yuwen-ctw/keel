package networth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"keel/internal/auth/authtest"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func TestHandlers(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, p := range []string{
		"/v1/reports/net-worth", "/v1/reports/net-worth?as_of=2026-02-30",
		"/v1/reports/net-worth/series?from=2026-11-19&to=2026-11-18", "/v1/reports/net-worth/series?to=2026-11-18&interval=day",
		"/v1/reports/net-worth-change?from=x&to=2026-11-18",
	} {
		rec := get(p)
		testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"invalid"`), "%s = %d %s", p, rec.Code, rec.Body)
	}
	rec := get("/v1/reports/net-worth?as_of=2026-11-18")
	var body map[string]json.RawMessage
	testdb.Require(t, rec.Code == http.StatusOK && json.Unmarshal(rec.Body.Bytes(), &body) == nil, "net-worth = %d %s", rec.Code, rec.Body)
	for _, k := range []string{"as_of", "available", "source", "net_worth", "incomplete", "valuation_start", "excluded"} {
		_, ok := body[k]
		testdb.Require(t, ok, "missing key %s in %s", k, rec.Body)
	}
	rec = get("/v1/reports/net-worth/series?from=2026-09-15&to=2026-11-18")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"points":[]`) && strings.Contains(rec.Body.String(), `"draft_count":0`), "series = %d %s", rec.Code, rec.Body)
	rec = get("/v1/reports/net-worth-change?from=2026-10-31&to=2026-11-18")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"split":false`), "change = %d %s", rec.Code, rec.Body)
}
