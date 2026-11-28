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
