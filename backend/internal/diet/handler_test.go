package diet_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"keel/internal/auth/authtest"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func TestListFoodsScope(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	_, err := testdb.Superuser(t, pool).Exec(context.Background(), `INSERT INTO diet.foods (user_id, kind, name, base_amount, base_unit, source, external_id)
		VALUES (NULL, 'food', '甘藍平均值', 100, 'g', 'tfda', 'H001')`)
	testdb.Require(t, err == nil, "insert tfda: %v", err)

	for _, p := range []string{"/v1/diet/foods?q=甘藍&scope=tfda", "/v1/diet/foods?q=甘藍&scope=all"} {
		rec := get(p)
		testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"owner":"tfda"`), "%s = %d %s", p, rec.Code, rec.Body)
	}
	for _, p := range []string{"/v1/diet/foods?q=甘藍", "/v1/diet/foods?q=甘藍&scope=mine", "/v1/diet/foods?archived=1&scope=mine"} {
		rec := get(p)
		testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"foods":[]`), "%s = %d %s", p, rec.Code, rec.Body)
	}
	for _, p := range []string{"/v1/diet/foods?scope=x", "/v1/diet/foods?archived=1&scope=tfda", "/v1/diet/foods?archived=1&scope=all", "/v1/diet/foods?archived=1&scope=x"} {
		rec := get(p)
		testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"scope"`), "%s = %d %s", p, rec.Code, rec.Body)
	}
}

func TestFromComponentsEndpoint(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/diet/foods/from-components", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:alice")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := post(`{"name":"醬油水","components":[{"name":"醬油","quantity":"10","unit":"ml","nutrients":{"energy":"5"},"source":"estimate"}]}`)
	testdb.Require(t, rec.Code == http.StatusCreated && strings.Contains(rec.Body.String(), `"kind":"recipe"`), "created = %d %s", rec.Code, rec.Body)
	rec = post(`{"name":"空","components":[]}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"components"`), "empty = %d %s", rec.Code, rec.Body)
}

func TestListMealsUpcomingParams(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/v1/diet/meals?upcoming=only")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"entries":[]`) && strings.Contains(rec.Body.String(), `"upcoming":[]`), "only = %d %s", rec.Code, rec.Body)
	rec = get("/v1/diet/meals?upcoming=x")
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"upcoming"`), "bad = %d %s", rec.Code, rec.Body)
}

func TestListMealsNoUpcomingKeyByDefault(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	req := httptest.NewRequest("GET", "/v1/diet/meals?from=2026-12-01&to=2026-12-01", nil)
	req.Header.Set("Authorization", "Bearer test:alice")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testdb.Require(t, rec.Code == http.StatusOK && !strings.Contains(rec.Body.String(), `"upcoming"`), "default = %d %s", rec.Code, rec.Body)
}
