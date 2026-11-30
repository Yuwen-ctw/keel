package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"keel/internal/platform/testdb"
)

func manualBody(id, kind, payload string) string {
	return fmt.Sprintf(`{"id":"%s","kind":"%s","occurred_on":"2026-11-10","payload":%s}`, id, kind, payload)
}

// manual 以新的 ID 手動新增一筆紀錄。
func (a *api) manual(user, kind, payload string) *httptest.ResponseRecorder {
	a.t.Helper()
	return a.do(user, "POST", "/v1/events/manual", manualBody(uuid.NewString(), kind, payload))
}

func TestManualAPI_ExpenseCreatesConfirmedWithDeduction(t *testing.T) {
	a := newAPI(t)
	exp := a.create("alice", "/v1/categories", `{"kind":"expense","name":"餐飲"}`)
	bud := a.create("alice", "/v1/categories", `{"kind":"budget","name":"生活費"}`)
	a.create("alice", "/v1/budget-rules", fmt.Sprintf(`{"expense_category_id":"%s","budget_id":"%s","effective_from":"2026-01-01"}`, exp, bud))
	id := uuid.NewString()
	rec := a.do("alice", "POST", "/v1/events/manual", manualBody(id, "general",
		fmt.Sprintf(`{"finance":{"expenses":[{"amount":"120","category_id":"%s"}]}}`, exp)))
	testdb.Require(t, rec.Code == http.StatusCreated, "manual = %d %s", rec.Code, rec.Body)
	var got struct {
		Created bool `json:"created"`
		Event   struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Source struct {
				Type string `json:"type"`
			} `json:"source"`
		} `json:"event"`
	}
	decode(t, rec.Body.Bytes(), &got)
	testdb.Require(t, got.Created && got.Event.ID == id && got.Event.Status == "confirmed" && got.Event.Source.Type == "manual", "got %s", rec.Body)

	rec = a.do("alice", "GET", "/v1/events?status=draft", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"items":[]`), "drafts %s", rec.Body)

	// 符合預算規則的支出要產生自動扣款
	rec = a.do("alice", "GET", "/v1/budgets/"+bud+"/entries", "")
	var be struct {
		Budget struct {
			Balance string `json:"balance"`
		} `json:"budget"`
		Items []struct {
			Amount string `json:"amount"`
			Kind   string `json:"kind"`
		} `json:"items"`
	}
	decode(t, rec.Body.Bytes(), &be)
	testdb.Require(t, rec.Code == http.StatusOK && len(be.Items) == 1 && be.Items[0].Kind == "auto_deduction" &&
		be.Items[0].Amount == "-120" && be.Budget.Balance == "-120", "budget entries %s", rec.Body)
}

func TestManualAPI_ExpenseBudgetOverrideDeductsFromOverride(t *testing.T) {
	a := newAPI(t)
	exp := a.create("alice", "/v1/categories", `{"kind":"expense","name":"餐飲"}`)
	ruled := a.create("alice", "/v1/categories", `{"kind":"budget","name":"生活費"}`)
	over := a.create("alice", "/v1/categories", `{"kind":"budget","name":"娛樂"}`)
	a.create("alice", "/v1/budget-rules", fmt.Sprintf(`{"expense_category_id":"%s","budget_id":"%s","effective_from":"2026-01-01"}`, exp, ruled))
	rec := a.manual("alice", "general",
		fmt.Sprintf(`{"finance":{"expenses":[{"amount":"80","category_id":"%s","budget_override_id":"%s"}]}}`, exp, over))
	testdb.Require(t, rec.Code == http.StatusCreated, "manual = %d %s", rec.Code, rec.Body)

	entries := func(bud string) (n int, amount, balance string) {
		rec := a.do("alice", "GET", "/v1/budgets/"+bud+"/entries", "")
		var be struct {
			Budget struct {
				Balance string `json:"balance"`
			} `json:"budget"`
			Items []struct {
				Amount string `json:"amount"`
			} `json:"items"`
		}
		decode(t, rec.Body.Bytes(), &be)
		if len(be.Items) > 0 {
			amount = be.Items[0].Amount
		}
		return len(be.Items), amount, be.Budget.Balance
	}
	n, amt, bal := entries(over)
	testdb.Require(t, n == 1 && amt == "-80" && bal == "-80", "override entries n=%d amount=%s balance=%s", n, amt, bal)
	n, _, _ = entries(ruled)
	testdb.Require(t, n == 0, "rule budget should have no entries, got %d", n)
}

func TestManualAPI_RetrySameIDReturns200(t *testing.T) {
	a := newAPI(t)
	exp := a.create("alice", "/v1/categories", `{"kind":"expense","name":"餐飲"}`)
	body := manualBody(uuid.NewString(), "general", fmt.Sprintf(`{"finance":{"expenses":[{"amount":"50","category_id":"%s"}]}}`, exp))
	rec := a.do("alice", "POST", "/v1/events/manual", body)
	testdb.Require(t, rec.Code == http.StatusCreated, "first = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "POST", "/v1/events/manual", body)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"created":false`), "retry = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/expenses", "")
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	decode(t, rec.Body.Bytes(), &list)
	testdb.Require(t, len(list.Items) == 1, "expenses %s", rec.Body)
}

func TestManualAPI_BadID(t *testing.T) {
	a := newAPI(t)
	rec := a.do("alice", "POST", "/v1/events/manual", manualBody("abc", "general", `{}`))
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "id", "bad id = %d %s", rec.Code, rec.Body)
}

func TestManualAPI_ScopeRejected(t *testing.T) {
	a := newAPI(t)
	exp := a.create("alice", "/v1/categories", `{"kind":"expense","name":"餐飲"}`)
	bud := a.create("alice", "/v1/categories", `{"kind":"budget","name":"生活費"}`)
	cash := a.create("alice", "/v1/accounts", `{"name":"現金","type":"cash","currency":"TWD"}`)
	cash2 := a.create("alice", "/v1/accounts", `{"name":"現金2","type":"cash","currency":"TWD"}`)
	broker := a.create("alice", "/v1/accounts", `{"name":"證券","type":"brokerage","currency":"USD","basket_mode":"holdings"}`)
	food := a.create("alice", "/v1/diet/foods", dietFoodBody)
	e := fmt.Sprintf(`{"amount":"10","category_id":"%s"}`, exp)
	meal := `{"eaten_at":"2026-11-10T08:00:00+08:00","name":"早餐","food_id":"` + food + `","quantity":"1","unit":"盒","source":"user"}`
	cases := []struct{ name, kind, payload string }{
		{"兩筆支出", "general", fmt.Sprintf(`{"finance":{"expenses":[%s,%s]}}`, e, e)},
		{"支出加交易", "general", fmt.Sprintf(`{"finance":{"expenses":[%s],"trades":[{"account_id":"%s","symbol":"VT","quantity":"1","price":"10","name":"VT","asset_class":"equity"}]}}`, e, broker)},
		{"轉移", "general", fmt.Sprintf(`{"finance":{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"10","amount_to":"10"}]}}`, cash, cash2)},
		{"餘額", "general", fmt.Sprintf(`{"finance":{"balances":[{"account_id":"%s","amount":"10"}]}}`, cash)},
		{"一筆預算移動", "general", fmt.Sprintf(`{"finance":{"budget_entries":[{"budget_id":"%s","amount":"-5","kind":"move"}]}}`, bud)},
		{"沒有財務內容", "general", `{}`},
		{"空的財務內容", "general", `{"finance":{}}`},
		{"飲食兩筆", "meal", `{"diet":{"entries":[` + meal + `,` + meal + `]}}`},
		{"飲食新食物", "meal", `{"diet":{"entries":[{"eaten_at":"2026-11-10T08:00:00+08:00","name":"x","food_ref":"ref:a","quantity":"1","unit":"g","source":"user"}],"new_foods":[{"ref":"a","save":false,"food":{"kind":"packaged","name":"x","base_amount":"100","base_unit":"g","nutrients":{"energy":"1"},"source":"user"}}]}}`},
		{"飲食拆解", "meal", `{"diet":{"entries":[{"eaten_at":"2026-11-10T08:00:00+08:00","name":"x","source":"user","components":[{"name":"a","nutrients":{"energy":"1"}}]}]}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := a.manual("alice", c.kind, c.payload)
			testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "payload", "%s = %d %s", c.name, rec.Code, rec.Body)
		})
	}
}

func TestManualAPI_BudgetMoveSameCurrency(t *testing.T) {
	a := newAPI(t)
	b1 := a.create("alice", "/v1/categories", `{"kind":"budget","name":"甲"}`)
	b2 := a.create("alice", "/v1/categories", `{"kind":"budget","name":"乙"}`)
	move := func(x, y string) string {
		return fmt.Sprintf(`{"finance":{"budget_entries":[{"budget_id":"%s","amount":"%s","kind":"move"},{"budget_id":"%s","amount":"%s","kind":"move"}]}}`, b1, x, b2, y)
	}
	rec := a.manual("alice", "general", move("-500", "500"))
	testdb.Require(t, rec.Code == http.StatusCreated, "move = %d %s", rec.Code, rec.Body)

	id := uuid.NewString()
	rec = a.do("alice", "POST", "/v1/events/manual", manualBody(id, "general", move("-500", "400")))
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "budget_entries", "unbalanced = %d %s", rec.Code, rec.Body)
	rec = a.do("alice", "GET", "/v1/events/"+id, "")
	testdb.Require(t, rec.Code == http.StatusNotFound, "leftover = %d %s", rec.Code, rec.Body)
}

func TestManualAPI_BudgetMoveCrossCurrency(t *testing.T) {
	a := newAPI(t)
	twd := a.create("alice", "/v1/categories", `{"kind":"budget","name":"台幣"}`)
	usd := a.create("alice", "/v1/categories", `{"kind":"budget","name":"美元","currency":"USD"}`)
	rec := a.manual("alice", "general", fmt.Sprintf(
		`{"finance":{"budget_entries":[{"budget_id":"%s","amount":"-3000","kind":"move"},{"budget_id":"%s","amount":"100","kind":"move"}]}}`, twd, usd))
	testdb.Require(t, rec.Code == http.StatusCreated, "cross = %d %s", rec.Code, rec.Body)
}

func TestManualAPI_MealWithFood(t *testing.T) {
	a := newAPI(t)
	food := a.create("alice", "/v1/diet/foods", `{"kind":"packaged","name":"白飯","base_amount":"100","base_unit":"g","nutrients":{"energy":"130"},"source":"user"}`)
	rec := a.manual("alice", "meal", `{"diet":{"entries":[{"eaten_at":"2026-11-10T12:00:00+08:00","name":"午餐白飯","food_id":"`+food+`","quantity":"150","unit":"g"}]}}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "meal = %d %s", rec.Code, rec.Body)
	var got struct {
		Event struct {
			Payload struct {
				Diet struct {
					Entries []struct {
						Nutrients map[string]any `json:"nutrients"`
					} `json:"entries"`
				} `json:"diet"`
			} `json:"payload"`
		} `json:"event"`
	}
	decode(t, rec.Body.Bytes(), &got)
	es := got.Event.Payload.Diet.Entries
	testdb.Require(t, len(es) == 1 && fmt.Sprint(es[0].Nutrients["energy"]) == "195", "entries %s", rec.Body)
}

func TestManualAPI_TradeNewInstrument(t *testing.T) {
	a := newAPI(t)
	broker := a.create("alice", "/v1/accounts", `{"name":"證券","type":"brokerage","currency":"USD","basket_mode":"holdings"}`)
	trade := func(symbol, extra string) string {
		return fmt.Sprintf(`{"finance":{"trades":[{"account_id":"%s","symbol":"%s","quantity":"2","price":"10"%s}]}}`, broker, symbol, extra)
	}
	rec := a.manual("alice", "general", trade("NEWCO", `,"name":"新公司","asset_class":"equity"`))
	testdb.Require(t, rec.Code == http.StatusCreated, "trade = %d %s", rec.Code, rec.Body)
	rec = a.manual("alice", "general", trade("OTHER", `,"name":"其他"`))
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "trades[0].asset_class", "no class = %d %s", rec.Code, rec.Body)
}

func TestManualAPI_FieldHasNoModulePrefix(t *testing.T) {
	a := newAPI(t)
	exp := a.create("alice", "/v1/categories", `{"kind":"expense","name":"餐飲"}`)
	rec := a.manual("alice", "general", fmt.Sprintf(`{"finance":{"expenses":[{"amount":"0","category_id":"%s"}]}}`, exp))
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "expenses[0].amount", "field = %d %s", rec.Code, rec.Body)
}

func TestManualAPI_EmptyFinanceMessage(t *testing.T) {
	a := newAPI(t)
	rec := a.manual("alice", "general", `{"finance":{}}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "payload" &&
		strings.Contains(rec.Body.String(), "請提供財務內容"), "empty = %d %s", rec.Code, rec.Body)
}

func TestManualAPI_SingleBudgetEntry(t *testing.T) {
	a := newAPI(t)
	bud := a.create("alice", "/v1/categories", `{"kind":"budget","name":"生活費"}`)
	for _, c := range []struct{ kind, amount string }{{"allocation", "100"}, {"withdrawal", "-100"}} {
		rec := a.manual("alice", "general", fmt.Sprintf(`{"finance":{"budget_entries":[{"budget_id":"%s","amount":"%s","kind":"%s"}]}}`, bud, c.amount, c.kind))
		testdb.Require(t, rec.Code == http.StatusCreated, "%s = %d %s", c.kind, rec.Code, rec.Body)
	}
}

func TestManualAPI_KindRejected(t *testing.T) {
	a := newAPI(t)
	rec := a.manual("alice", "salary", `{}`)
	testdb.Require(t, rec.Code == http.StatusBadRequest && jsonField(rec.Body.Bytes()) == "kind", "kind = %d %s", rec.Code, rec.Body)
}
