package diet_test

import (
	"context"
	"encoding/json"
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

func foodsTagHandler(t *testing.T) func(method, path, body string) *httptest.ResponseRecorder {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	return func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:alice")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
}

func createFoodHTTP(t *testing.T, do func(method, path, body string) *httptest.ResponseRecorder, name, source string) string {
	t.Helper()
	rec := do("POST", "/v1/diet/foods", `{"kind":"food","name":"`+name+`","base_amount":"1","base_unit":"份","nutrients":{"energy":"100"},"source":"`+source+`"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "create %s = %d %s", name, rec.Code, rec.Body)
	var f struct{ ID string }
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &f) == nil, "decode")
	return f.ID
}

func TestHandler_FoodsTag(t *testing.T) {
	do := foodsTagHandler(t)
	createFoodHTTP(t, do, "官網拿鐵", "web")
	createFoodHTTP(t, do, "標示餅乾", "label")
	rec := do("GET", "/v1/diet/foods?tag=web", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "官網拿鐵") && !strings.Contains(rec.Body.String(), "標示餅乾"),
		"tag=web = %d %s", rec.Code, rec.Body)
	rec = do("GET", "/v1/diet/foods?tag=foo", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"tag"`), "tag=foo = %d %s", rec.Code, rec.Body)
}

func TestHandler_FoodsTagIgnoredForArchived(t *testing.T) {
	do := foodsTagHandler(t)
	id := createFoodHTTP(t, do, "舊標示", "label")
	rec := do("POST", "/v1/diet/foods/"+id+"/archive", "")
	testdb.Require(t, rec.Code < 300, "archive = %d %s", rec.Code, rec.Body)
	rec = do("GET", "/v1/diet/foods?archived=1&tag=web", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "舊標示"), "archived = %d %s", rec.Code, rec.Body)
}

// HTTP 建立食品只套 Normalize：save 這類 AI 整理的欄位不會被吃掉，回 invalid 並指出欄位。
func TestHTTPFoodNotAINormalized(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/diet/foods", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:alice")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := post(`{"kind":"food","name":"a","base_amount":"1","base_unit":"g","source":"label","save":true}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"save"`), "save = %d %s", rec.Code, rec.Body)
	rec = post(`{"kind":"food","name":"b","base_amount":"1","base_unit":"g","source":"web","looked_up_at":"2026-12-06"}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"looked_up_at"`), "date = %d %s", rec.Code, rec.Body)
	rec = post(`{"kind":"food","name":"c","base_amount":"1","base_unit":"g","source":"web"}`)
	testdb.Require(t, rec.Code == http.StatusCreated && !strings.Contains(rec.Body.String(), `"looked_up_at":null`), "web 無日期 = %d %s", rec.Code, rec.Body)
}

// errorOf 取出錯誤回應的 field 與 message。
func errorOf(t *testing.T, rec *httptest.ResponseRecorder) (field, message string) {
	t.Helper()
	var body struct {
		Error struct{ Field, Message string }
	}
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &body) == nil, "decode error body: %s", rec.Body)
	return body.Error.Field, body.Error.Message
}

// 存成組合經共用解碼：前端送的明細形狀照舊接受；未知欄位、型別錯誤、多餘內容與過大本文都指出欄位。
func TestFromComponentsDecode(t *testing.T) {
	do := foodsTagHandler(t)
	// 與前端 componentInput() 相同的鍵（food_id 為 null、nutrients 為物件）
	rec := do("POST", "/v1/diet/foods/from-components", `{"name":"沙拉","components":[{"name":"生菜","food_id":null,"quantity":"50","unit":"g","nutrients":{"energy":"10"},"source":"estimate"}]}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "frontend shape = %d %s", rec.Code, rec.Body)

	cases := []struct{ body, field, msg string }{
		{`{"name":"x","components":[{"name":"a","quantity":"1","unit":"g","source":"estimate","foo":1}]}`, "components[0].foo", "不支援的欄位 foo"},
		{`{"name":1,"components":[]}`, "name", "型別不符，應為字串"},
		{`{"name":"x","components":[{"name":"a","unit":2}]}`, "components[0].unit", "型別不符，應為字串"},
		{`{"name":"x","components":[]} {}`, "body", "多餘的內容"},
		{`{"name":"` + strings.Repeat("x", 1<<20) + `"}`, "body", "請求內容超過 1 MiB"},
	}
	for _, c := range cases {
		rec := do("POST", "/v1/diet/foods/from-components", c.body)
		field, msg := errorOf(t, rec)
		testdb.Require(t, rec.Code == http.StatusBadRequest && field == c.field && msg == c.msg, "%.60s = %d field=%q msg=%q", c.body, rec.Code, field, msg)
	}
}

// 修改食品不接受舊來源 official 與已停用的 source_urls，錯誤指出欄位。
func TestUpdateFoodRejectsLegacySource(t *testing.T) {
	do := foodsTagHandler(t)
	id := createFoodHTTP(t, do, "拿鐵", "web")
	cases := []struct{ body, field string }{
		{`{"kind":"food","name":"拿鐵","base_amount":"1","base_unit":"份","source":"official"}`, "source"},
		{`{"kind":"food","name":"拿鐵","base_amount":"1","base_unit":"份","source":"web","source_urls":["https://example.com/"]}`, "source_urls"},
	}
	for _, c := range cases {
		rec := do("PUT", "/v1/diet/foods/"+id, c.body)
		field, _ := errorOf(t, rec)
		testdb.Require(t, rec.Code == http.StatusBadRequest && field == c.field, "%s = %d %s", c.field, rec.Code, rec.Body)
	}
}

// 建立食品本文過大時與共用解碼相同，回「請求內容超過 1 MiB」。
func TestCreateFoodBodyTooLarge(t *testing.T) {
	do := foodsTagHandler(t)
	rec := do("POST", "/v1/diet/foods", `{"name":"`+strings.Repeat("x", 1<<20)+`"}`)
	field, msg := errorOf(t, rec)
	testdb.Require(t, rec.Code == http.StatusBadRequest && field == "body" && msg == "請求內容超過 1 MiB", "too large = %d %s", rec.Code, rec.Body)
}
