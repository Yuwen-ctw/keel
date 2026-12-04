package accounts_test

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
		rec := do("POST", "/v1/accounts", fmt.Sprintf(`{"name":"%s","type":"cash","currency":"TWD"}`, n))
		testdb.Require(t, rec.Code == http.StatusCreated, "create %s = %d %s", n, rec.Code, rec.Body)
		var a struct{ ID string }
		testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &a) == nil, "decode")
		ids = append(ids, a.ID)
	}
	rec := do("PUT", "/v1/accounts/order", fmt.Sprintf(`{"type":"cash","ids":["%s","%s"]}`, ids[1], ids[0]))
	testdb.Require(t, rec.Code == http.StatusNoContent, "order = %d %s", rec.Code, rec.Body)
	rec = do("GET", "/v1/accounts", "")
	testdb.Require(t, strings.Index(rec.Body.String(), `"B"`) < strings.Index(rec.Body.String(), `"A"`), "list %s", rec.Body)

	rec = do("PUT", "/v1/accounts/order", fmt.Sprintf(`{"type":"cash","ids":["%s"]}`, ids[0]))
	testdb.Require(t, rec.Code == http.StatusConflict, "mismatch = %d %s", rec.Code, rec.Body)
	rec = do("PUT", "/v1/accounts/order", fmt.Sprintf(`{"type":"nope","ids":["%s"]}`, ids[0]))
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"type"`), "bad type = %d %s", rec.Code, rec.Body)
}
