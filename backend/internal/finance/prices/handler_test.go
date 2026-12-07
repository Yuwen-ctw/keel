package prices_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"keel/internal/auth/authtest"
	"keel/internal/platform/clock"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func TestQuotes_Handler(t *testing.T) {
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

	rec := do("GET", "/v1/quotes", "")
	testdb.Require(t, rec.Code == http.StatusOK, "get = %d %s", rec.Code, rec.Body)
	var res struct {
		Prices []map[string]any `json:"prices"`
		Fx     []map[string]any `json:"fx"`
	}
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &res) == nil, "decode %s", rec.Body)
	testdb.Require(t, res.Prices != nil && len(res.Prices) == 0 && len(res.Fx) == 1 &&
		res.Fx[0]["symbol"] == "USDTWD" && res.Fx[0]["value"] == nil && res.Fx[0]["market"] == nil, "body %s", rec.Body)

	before := clock.TodayTaipei(time.Now())
	rec = do("PUT", "/v1/quotes", `{"kind":"fx","symbol":"USDTWD","value":"32"}`)
	after := clock.TodayTaipei(time.Now())
	testdb.Require(t, rec.Code == http.StatusOK, "put = %d %s", rec.Code, rec.Body)
	var q map[string]any
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &q) == nil, "decode %s", rec.Body)
	testdb.Require(t, q["value"] == "32" && q["source"] == "manual" && (q["date"] == before || q["date"] == after), "body %s", rec.Body)

	// 本文不接受 date：解碼器拒絕未知欄位，不會寫入。
	rec = do("PUT", "/v1/quotes", `{"kind":"fx","symbol":"USDTWD","value":"33","date":"2020-01-01"}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"field":"date"`), "put date = %d %s", rec.Code, rec.Body)
	rec = do("GET", "/v1/quotes", "")
	testdb.Require(t, strings.Contains(rec.Body.String(), `"value":"32"`), "after rejected put %s", rec.Body)

	rec = do("PUT", "/v1/quotes", `{"kind":"price","market":"TW","symbol":"2330","value":"950"}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"symbol"`), "not held = %d %s", rec.Code, rec.Body)

	for _, r := range [][2]string{{"GET", "/v1/manual-prices"}, {"POST", "/v1/manual-prices"}} {
		rec = do(r[0], r[1], "{}")
		testdb.Require(t, rec.Code == http.StatusNotFound, "%s %s = %d", r[0], r[1], rec.Code)
	}
}
