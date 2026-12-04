package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"keel/internal/auth/authtest"
	"keel/internal/chat"
	"keel/internal/finance/investments"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

type api struct {
	t    *testing.T
	h    http.Handler
	pool *pgxpool.Pool
}

func newAPI(t *testing.T) *api {
	t.Helper()
	pool := testdb.New(t)
	return &api{t: t, h: server.New(pool, authtest.Verifier{}), pool: pool}
}

func (a *api) do(user, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test:"+user)
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

// create 以 HTTP 建立資源並回傳 id。
func (a *api) create(user, path, body string) string {
	a.t.Helper()
	rec := a.do(user, "POST", path, body)
	testdb.Require(a.t, rec.Code == http.StatusCreated, "POST %s = %d %s", path, rec.Code, rec.Body)
	var v struct{ ID string }
	testdb.Require(a.t, json.Unmarshal(rec.Body.Bytes(), &v) == nil && v.ID != "", "no id in %s", rec.Body)
	return v.ID
}

// instrument 直接以服務建立標的（API 不提供新增）並回傳 id。
func (a *api) instrument(user, symbol string) string {
	a.t.Helper()
	rec := a.do(user, "GET", "/v1/ping", "")
	var p struct {
		UserID uuid.UUID `json:"user_id"`
	}
	testdb.Require(a.t, rec.Code == http.StatusOK && json.Unmarshal(rec.Body.Bytes(), &p) == nil, "ping = %d %s", rec.Code, rec.Body)
	i, err := (&investments.Service{Pool: a.pool}).Create(context.Background(), p.UserID,
		investments.Instrument{Symbol: symbol, Market: "US", Currency: "USD", AssetClass: "equity"})
	testdb.Require(a.t, err == nil, "create instrument: %v", err)
	return i.ID.String()
}

func (a *api) draft(user, catID, amount, occurredOn string) string {
	a.t.Helper()
	return a.create(user, "/v1/events", fmt.Sprintf(
		`{"kind":"general","occurred_on":"%s","payload":{"finance":{"expenses":[{"amount":"%s","category_id":"%s"}]}}}`, occurredOn, amount, catID))
}

func TestGetByID_OtherUserNotFound(t *testing.T) {
	a := newAPI(t)
	exp := a.create("alice", "/v1/categories", `{"kind":"expense","name":"餐飲"}`)
	bud := a.create("alice", "/v1/categories", `{"kind":"budget","name":"儲蓄"}`)
	cases := []struct{ name, path, id string }{
		{"accounts", "/v1/accounts", a.create("alice", "/v1/accounts", `{"name":"甲","type":"cash","currency":"TWD"}`)},
		{"categories", "/v1/categories", exp},
		{"budget-rules", "/v1/budget-rules", a.create("alice", "/v1/budget-rules",
			fmt.Sprintf(`{"expense_category_id":"%s","budget_id":"%s","effective_from":"2026-01-01"}`, exp, bud))},
		{"instruments", "/v1/instruments", a.instrument("alice", "VT")},
		{"recurring", "/v1/recurring", a.create("alice", "/v1/recurring", fmt.Sprintf(
			`{"from_event_id":"%s","name":"房租","every_months":1,"day_of_month":5,"next_on":"2026-11-05"}`, a.draft("alice", exp, "11000", "2026-11-05")))},
		{"instructions", "/v1/instructions", a.create("alice", "/v1/instructions", `{"text":"回答要簡短"}`)},
		{"conversations", "/v1/conversations", a.create("alice", "/v1/conversations", ``)},
		{"events", "/v1/events", a.draft("alice", exp, "100", "2026-11-01")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := c.path + "/" + c.id
			rec := a.do("alice", "GET", p, "")
			testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), c.id), "alice %s = %d %s", p, rec.Code, rec.Body)
			rec = a.do("bob", "GET", p, "")
			testdb.Require(t, rec.Code == http.StatusNotFound && strings.Contains(rec.Body.String(), `"not_found"`), "bob %s = %d %s", p, rec.Code, rec.Body)
			rec = a.do("alice", "GET", c.path+"/11111111-1111-1111-1111-111111111111", "")
			testdb.Require(t, rec.Code == http.StatusNotFound, "missing = %d %s", rec.Code, rec.Body)
			rec = a.do("alice", "GET", c.path+"/not-a-uuid", "")
			testdb.Require(t, rec.Code == http.StatusBadRequest, "bad id = %d %s", rec.Code, rec.Body)
		})
	}
}

func TestLists_ReturnItemsObject(t *testing.T) {
	a := newAPI(t)
	conv := a.create("alice", "/v1/conversations", ``)
	paths := []string{
		"/v1/accounts", "/v1/categories?kind=expense", "/v1/budget-rules", "/v1/instruments",
		"/v1/recurring", "/v1/conversations", "/v1/conversations/" + conv + "/messages", "/v1/instructions", "/v1/events",
	}
	for _, p := range paths {
		rec := a.do("alice", "GET", p, "")
		testdb.Require(t, rec.Code == http.StatusOK, "%s = %d %s", p, rec.Code, rec.Body)
		var body map[string]json.RawMessage
		testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &body) == nil, "%s not object: %s", p, rec.Body)
		items := strings.TrimSpace(string(body["items"]))
		testdb.Require(t, strings.HasPrefix(items, "["), "%s items = %q", p, items)
		_, hasNext := body["next"]
		testdb.Require(t, !hasNext, "%s unexpected next: %s", p, rec.Body)
	}
}

func TestEventsList_Pagination(t *testing.T) {
	a := newAPI(t)
	exp := a.create("alice", "/v1/categories", `{"kind":"expense","name":"餐飲"}`)
	want := map[string]bool{}
	for i := 0; i < 25; i++ {
		want[a.draft("alice", exp, "10", "2026-11-01")] = true
	}
	seen := map[string]bool{}
	var pages []int
	path := "/v1/events?limit=10"
	var last time.Time
	for {
		rec := a.do("alice", "GET", path, "")
		testdb.Require(t, rec.Code == http.StatusOK, "page = %d %s", rec.Code, rec.Body)
		var body struct {
			Items []struct {
				ID        string    `json:"id"`
				CreatedAt time.Time `json:"created_at"`
			} `json:"items"`
			Next string `json:"next"`
		}
		testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &body) == nil, "decode %s", rec.Body)
		pages = append(pages, len(body.Items))
		for _, it := range body.Items {
			testdb.Require(t, !seen[it.ID], "duplicate %s", it.ID)
			testdb.Require(t, last.IsZero() || !it.CreatedAt.After(last), "not descending")
			last = it.CreatedAt
			seen[it.ID] = true
		}
		if body.Next == "" {
			break
		}
		testdb.Require(t, len(pages) < 5, "too many pages")
		path = "/v1/events?limit=10&before=" + body.Next
	}
	testdb.Require(t, fmt.Sprint(pages) == "[10 10 5]", "pages = %v", pages)
	testdb.Require(t, len(seen) == 25, "seen %d", len(seen))
	for id := range want {
		testdb.Require(t, seen[id], "missing %s", id)
	}
	rec := a.do("alice", "GET", "/v1/events?limit=10&before=garbage", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"before"`), "bad cursor = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/events?limit=10&before=2026-01-01T00:00:00Z,not-a-uuid", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad cursor id = %d %s", rec.Code, rec.Body)
}

func TestMessagesList_EmptyHasNoNext(t *testing.T) {
	a := newAPI(t)
	conv := a.create("alice", "/v1/conversations", ``)
	rec := a.do("alice", "GET", "/v1/conversations/"+conv+"/messages", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"items":[]`) && !strings.Contains(rec.Body.String(), `"next"`), "empty = %d %s", rec.Code, rec.Body)
}

// 紀錄頁與預算詳細頁的 API 必須帶出幣別，合計依幣別分列（台幣在前）。
func TestRecordsAndBudgetEntries_Currency(t *testing.T) {
	a := newAPI(t)
	exp := a.create("alice", "/v1/categories", `{"kind":"expense","name":"旅遊"}`)
	inc := a.create("alice", "/v1/categories", `{"kind":"income","name":"薪資"}`)
	bud := a.create("alice", "/v1/categories", `{"kind":"budget","name":"美元旅費","currency":"USD"}`)
	acct := a.create("alice", "/v1/accounts", `{"name":"美元帳戶","type":"cash","currency":"USD"}`)
	confirm := func(payload string) {
		id := a.create("alice", "/v1/events", `{"kind":"general","occurred_on":"2026-11-10","payload":{"finance":`+payload+`}}`)
		rec := a.do("alice", "POST", "/v1/events/"+id+"/confirm", "")
		testdb.Require(t, rec.Code == http.StatusOK, "confirm = %d %s", rec.Code, rec.Body)
	}
	confirm(fmt.Sprintf(`{"expenses":[{"amount":"12.5","currency":"USD","category_id":"%s","budget_override_id":"%s"},{"amount":"300","category_id":"%s"}]}`, exp, bud, exp))
	confirm(fmt.Sprintf(`{"incomes":[{"amount":"100","category_id":"%s","account_id":"%s"},{"amount":"40000","category_id":"%s"}]}`, inc, acct, inc))

	type money struct {
		Currency string `json:"currency"`
		Amount   string `json:"amount"`
	}
	type records struct {
		Items  []money `json:"items"`
		Totals struct {
			Count      int     `json:"count"`
			ByCurrency []money `json:"by_currency"`
		} `json:"totals"`
	}
	for _, c := range []struct{ path, usd, twd string }{{"/v1/expenses", "12.5", "300"}, {"/v1/incomes", "100", "40000"}} {
		rec := a.do("alice", "GET", c.path, "")
		var got records
		testdb.Require(t, rec.Code == http.StatusOK && json.Unmarshal(rec.Body.Bytes(), &got) == nil, "%s = %d %s", c.path, rec.Code, rec.Body)
		cur := map[string]string{}
		for _, it := range got.Items {
			cur[it.Amount] = it.Currency
		}
		testdb.Require(t, len(got.Items) == 2 && cur[c.usd] == "USD" && cur[c.twd] == "TWD", "%s items = %s", c.path, rec.Body)
		testdb.Require(t, got.Totals.Count == 2 && len(got.Totals.ByCurrency) == 2 &&
			got.Totals.ByCurrency[0] == money{"TWD", c.twd} && got.Totals.ByCurrency[1] == money{"USD", c.usd}, "%s totals = %s", c.path, rec.Body)
	}

	rec := a.do("alice", "GET", "/v1/budgets/"+bud+"/entries", "")
	var be struct {
		Budget struct {
			Currency string `json:"currency"`
			Balance  string `json:"balance"`
		} `json:"budget"`
		Items []struct {
			Amount string `json:"amount"`
		} `json:"items"`
	}
	testdb.Require(t, rec.Code == http.StatusOK && json.Unmarshal(rec.Body.Bytes(), &be) == nil &&
		be.Budget.Currency == "USD" && be.Budget.Balance == "-12.5" && len(be.Items) == 1, "entries = %d %s", rec.Code, rec.Body)
}

func TestEventsSummary_DraftExpenseTotals(t *testing.T) {
	a := newAPI(t)
	exp := a.create("alice", "/v1/categories", `{"kind":"expense","name":"餐飲"}`)
	// 美元草稿支出另列，不與台幣相加
	a.create("alice", "/v1/events", fmt.Sprintf(
		`{"kind":"general","occurred_on":"2026-11-05","payload":{"finance":{"expenses":[{"amount":"12.5","currency":"USD","category_id":"%s"}]}}}`, exp))
	a.draft("alice", exp, "350", "2026-11-01")
	a.draft("alice", exp, "-100", "2026-11-02")
	discarded := a.draft("alice", exp, "999", "2026-11-03")
	testdb.Require(t, a.do("alice", "POST", "/v1/events/"+discarded+"/discard", "").Code == http.StatusNoContent, "discard")
	confirmed := a.draft("alice", exp, "777", "2026-11-04")
	testdb.Require(t, a.do("alice", "POST", "/v1/events/"+confirmed+"/confirm", "").Code == http.StatusOK, "confirm")

	rec := a.do("alice", "GET", "/v1/events/summary?status=draft", "")
	testdb.Require(t, rec.Code == http.StatusOK, "summary = %d %s", rec.Code, rec.Body)
	type money struct {
		Currency string `json:"currency"`
		Amount   string `json:"amount"`
	}
	var got struct {
		Count         int     `json:"count"`
		ExpenseTotals []money `json:"expense_totals"`
	}
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &got) == nil && got.Count == 3 && len(got.ExpenseTotals) == 2 &&
		got.ExpenseTotals[0] == money{"TWD", "250"} && got.ExpenseTotals[1] == money{"USD", "12.5"}, "summary = %s", rec.Body)

	rec = a.do("bob", "GET", "/v1/events/summary?status=draft", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"count":0`) && strings.Contains(rec.Body.String(), `"expense_totals":[]`), "bob = %d %s", rec.Code, rec.Body)

	for _, q := range []string{"", "?status=confirmed", "?status=bogus"} {
		rec = a.do("alice", "GET", "/v1/events/summary"+q, "")
		testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"status"`), "summary%s = %d %s", q, rec.Code, rec.Body)
	}
}

func TestMessagesList_NextIsOldestSeqWhenFull(t *testing.T) {
	a := newAPI(t)
	var uid uuid.UUID
	testdb.Require(t, a.pool.QueryRow(context.Background(), `SELECT core.ensure_user($1)`, "alice").Scan(&uid) == nil, "ensure_user")
	conv := a.create("alice", "/v1/conversations", ``)
	convID := uuid.MustParse(conv)
	err := db.WithUserTx(context.Background(), a.pool, uid, func(tx pgx.Tx) error {
		for i := 0; i < 5; i++ {
			if _, err := chat.AppendMessage(context.Background(), tx, uid, convID, "user", fmt.Sprintf("m%d", i), nil, nil, ""); err != nil {
				return err
			}
		}
		return nil
	})
	testdb.Require(t, err == nil, "append: %v", err)

	type page struct {
		Items []struct {
			Seq int64 `json:"seq"`
		} `json:"items"`
		Next string `json:"next"`
	}
	get := func(q string) page {
		rec := a.do("alice", "GET", "/v1/conversations/"+conv+"/messages"+q, "")
		var p page
		testdb.Require(t, rec.Code == http.StatusOK && json.Unmarshal(rec.Body.Bytes(), &p) == nil, "messages%s = %d %s", q, rec.Code, rec.Body)
		return p
	}
	p := get("?limit=2")
	testdb.Require(t, len(p.Items) == 2 && p.Items[0].Seq == 5 && p.Items[1].Seq == 4 && p.Next == "4", "page1 %+v", p)
	p = get("?limit=2&before=" + p.Next)
	testdb.Require(t, len(p.Items) == 2 && p.Items[0].Seq == 3 && p.Next == "2", "page2 %+v", p)
	p = get("?limit=2&before=" + p.Next)
	testdb.Require(t, len(p.Items) == 1 && p.Items[0].Seq == 1 && p.Next == "", "page3 %+v", p)
}

// 事件 API 掛有快照修正模組：沒有快照的日期回 invalid（date），而不是「未知的模組」。
func TestEvents_SnapshotRevisionModuleWired(t *testing.T) {
	a := newAPI(t)
	rec := a.do("alice", "POST", "/v1/events", `{"kind":"snapshot_revision","occurred_on":"2026-11-25","payload":{"analytics":{"date":"2026-10-31"}}}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), `"field":"date"`), "got %d %s", rec.Code, rec.Body.String())
}

func TestCategoryPatch_ArchiveAndUnarchive(t *testing.T) {
	a := newAPI(t)
	id := a.create("alice", "/v1/categories", `{"kind":"budget","name":"旅費"}`)
	path := "/v1/categories/" + id
	rec := a.do("alice", "PATCH", path, `{"status":"archived"}`)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"status":"archived"`), "archive = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "PATCH", path, `{"status":"active"}`)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"status":"active"`), "unarchive = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "PATCH", path, `{"status":"active"}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "此分類未封存"), "unarchive active = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "PATCH", path, `{"status":"deleted"}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad status = %d %s", rec.Code, rec.Body)
	rec = a.do("bob", "PATCH", path, `{"status":"active"}`)
	testdb.Require(t, rec.Code == http.StatusNotFound, "other user = %d %s", rec.Code, rec.Body)
}

func TestCategoryDelete_API(t *testing.T) {
	a := newAPI(t)
	id := a.create("alice", "/v1/categories", `{"kind":"expense","name":"建錯"}`)
	rec := a.do("bob", "DELETE", "/v1/categories/"+id, "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "other user = %d %s", rec.Code, rec.Body)
	used := a.create("alice", "/v1/categories", `{"kind":"expense","name":"有草稿"}`)
	a.draft("alice", used, "10", "2026-11-01")
	rec = a.do("alice", "DELETE", "/v1/categories/"+used, "")
	testdb.Require(t, rec.Code == http.StatusConflict && strings.Contains(rec.Body.String(), "有草稿使用此分類"), "used = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "DELETE", "/v1/categories/"+id, "")
	testdb.Require(t, rec.Code == http.StatusNoContent, "delete = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/categories/"+id, "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "after delete = %d", rec.Code)
}

// 帳戶歷史端點與 GET /v1/accounts/{id} 共用路徑前綴，兩者都要能被路由到。
func TestAccountHistory_RoutesAndErrors(t *testing.T) {
	a := newAPI(t)
	acct := a.create("alice", "/v1/accounts", `{"name":"銀行","type":"cash","currency":"TWD"}`)
	rec := a.do("alice", "GET", "/v1/accounts/"+acct, "")
	testdb.Require(t, rec.Code == http.StatusOK, "account = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/accounts/"+acct+"/snapshots?limit=1", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"snapshots":[]`) &&
		strings.Contains(rec.Body.String(), `"balance":null`), "snapshots = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/accounts/"+acct+"/snapshots?limit=abc", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "invalid limit"), "limit = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/accounts/"+acct+"/transfers", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "transfers cash = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/accounts/not-a-uuid/snapshots", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "bad id = %d %s", rec.Code, rec.Body)
	rec = a.do("bob", "GET", "/v1/accounts/"+acct+"/snapshots", "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "other user = %d %s", rec.Code, rec.Body)
}
