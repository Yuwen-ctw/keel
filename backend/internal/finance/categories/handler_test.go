package categories_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"keel/internal/auth/authtest"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func TestHandler_Order(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:alice")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	var ids []string
	for _, n := range []string{"A", "B"} {
		rec := do("POST", "/v1/categories", fmt.Sprintf(`{"kind":"expense","name":"%s"}`, n))
		testdb.Require(t, rec.Code == http.StatusCreated, "create %s = %d %s", n, rec.Code, rec.Body)
		var c struct{ ID string }
		testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &c) == nil, "decode")
		ids = append(ids, c.ID)
	}
	rec := do("PUT", "/v1/categories/order", fmt.Sprintf(`{"kind":"expense","parent_id":null,"ids":["%s","%s"]}`, ids[1], ids[0]))
	testdb.Require(t, rec.Code == http.StatusNoContent, "order = %d %s", rec.Code, rec.Body)
	rec = do("GET", "/v1/categories?kind=expense", "")
	testdb.Require(t, strings.Index(rec.Body.String(), `"B"`) < strings.Index(rec.Body.String(), `"A"`), "list %s", rec.Body)

	rec = do("PUT", "/v1/categories/order", fmt.Sprintf(`{"kind":"nope","parent_id":null,"ids":["%s"]}`, ids[0]))
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"kind"`), "bad kind = %d %s", rec.Code, rec.Body)
	rec = do("PUT", "/v1/categories/order", fmt.Sprintf(`{"kind":"expense","parent_id":null,"ids":["%s"]}`, ids[0]))
	testdb.Require(t, rec.Code == http.StatusConflict, "mismatch = %d %s", rec.Code, rec.Body)
	rec = do("PUT", "/v1/categories/order", `{"kind":"expense","ids":["not-a-uuid"]}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad uuid = %d %s", rec.Code, rec.Body)
}
