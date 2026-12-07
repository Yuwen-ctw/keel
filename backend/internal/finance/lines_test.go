package finance_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"keel/internal/auth/authtest"
	"keel/internal/core/events"
	"keel/internal/finance"
	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

type fixture struct {
	t    *testing.T
	ev   *events.Service
	cat  *categories.Service
	acc  *accounts.Service
	uid  uuid.UUID
	food uuid.UUID // expense
	pay  uuid.UUID // income
	fund uuid.UUID // budget
	tag  uuid.UUID // tag
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	f := &fixture{
		t:   t,
		ev:  &events.Service{Pool: pool, Modules: []events.Module{finance.Module{}}},
		cat: &categories.Service{Pool: pool},
		acc: &accounts.Service{Pool: pool},
		uid: testdb.NewUser(t, pool),
	}
	f.food = f.category(categories.KindExpense, "餐飲")
	f.pay = f.category(categories.KindIncome, "薪資")
	f.fund = f.category(categories.KindBudget, "生活費")
	f.tag = f.category(categories.KindTag, "旅行")
	return f
}

func (f *fixture) category(kind categories.Kind, name string) uuid.UUID {
	f.t.Helper()
	c, err := f.cat.Create(context.Background(), f.uid, categories.CreateInput{Kind: kind, Name: name})
	testdb.Require(f.t, err == nil, "create category: %v", err)
	return c.ID
}

func (f *fixture) account(name, currency string, typ accounts.Type) uuid.UUID {
	f.t.Helper()
	a, err := f.acc.Create(context.Background(), f.uid, accounts.Account{Name: name, Type: typ, Currency: currency, BasketMode: basket(typ)})
	testdb.Require(f.t, err == nil, "create account: %v", err)
	return a.ID
}

func (f *fixture) draft(lines string) (events.Event, error) {
	return f.ev.CreateDraft(context.Background(), f.uid, events.CreateInput{
		Kind: "general", OccurredOn: "2026-11-01", Source: events.Source{Type: "manual"},
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
}

func wantApp(t *testing.T, err error, code, field string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr, got %v", err)
	testdb.Require(t, ae.Code == code && ae.Field == field, "want %s/%s, got %s/%s (%s)", code, field, ae.Code, ae.Field, ae.Message)
}

func readLines(t *testing.T, ev events.Event) finance.Lines {
	t.Helper()
	var l finance.Lines
	err := json.Unmarshal(ev.Payload["finance"], &l)
	testdb.Require(t, err == nil, "decode payload %s: %v", ev.Payload["finance"], err)
	return l
}

func TestLines_RejectsWrongCategoryKind(t *testing.T) {
	f := setup(t)
	_, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s"}]}`, f.pay))
	wantApp(t, err, "invalid", "expenses[0].category_id")
	_, err = f.draft(fmt.Sprintf(`{"incomes":[{"amount":"100","category_id":"%s"}]}`, f.food))
	wantApp(t, err, "invalid", "incomes[0].category_id")
	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s","tag_ids":["%s"]}]}`, f.food, f.fund))
	wantApp(t, err, "invalid", "expenses[0].tag_ids[0]")
	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s","budget_override_id":"%s"}]}`, f.food, f.tag))
	wantApp(t, err, "invalid", "expenses[0].budget_override_id")
	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s"}]}`, uuid.New()))
	wantApp(t, err, "invalid", "expenses[0].category_id")
}

func TestLines_RejectsArchivedCategory(t *testing.T) {
	f := setup(t)
	_, err := f.cat.Archive(context.Background(), f.uid, f.food)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s"}]}`, f.food))
	wantApp(t, err, "invalid", "expenses[0].category_id")
}

func TestLines_AcceptsNegativeExpenseRejectsZero(t *testing.T) {
	f := setup(t)
	ev, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"-300","merchant":"店家","category_id":"%s","tag_ids":["%s"]}]}`, f.food, f.tag))
	testdb.Require(t, err == nil, "refund: %v", err)
	l := readLines(t, ev)
	testdb.Require(t, len(l.Expenses) == 1 && l.Expenses[0].Amount.String() == "-300" && l.Expenses[0].Merchant == "店家", "got %+v", l.Expenses)
	testdb.Require(t, len(l.Expenses[0].TagIDs) == 1 && l.Expenses[0].TagIDs[0] == f.tag, "tags %+v", l.Expenses[0].TagIDs)

	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"0","category_id":"%s"}]}`, f.food))
	wantApp(t, err, "invalid", "expenses[0].amount")
	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"1.005","category_id":"%s"}]}`, f.food))
	wantApp(t, err, "invalid", "expenses[0].amount")
}

func TestLines_RejectsNegativeIncome(t *testing.T) {
	f := setup(t)
	_, err := f.draft(fmt.Sprintf(`{"incomes":[{"amount":"-1","category_id":"%s"}]}`, f.pay))
	wantApp(t, err, "invalid", "incomes[0].amount")
	ev, err := f.draft(fmt.Sprintf(`{"incomes":[{"amount":"50000","category_id":"%s"}]}`, f.pay))
	testdb.Require(t, err == nil, "income: %v", err)
	testdb.Require(t, readLines(t, ev).Incomes[0].Amount.String() == "50000", "got %s", ev.Payload["finance"])
}

func TestLines_BudgetEntrySignByKind(t *testing.T) {
	f := setup(t)
	for _, c := range []struct{ kind, amount string }{{"allocation", "-1"}, {"withdrawal", "1"}, {"move", "0"}} {
		_, err := f.draft(fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"%s","kind":"%s"}]}`, f.fund, c.amount, c.kind))
		wantApp(t, err, "invalid", "budget_entries[0].amount")
	}
	_, err := f.draft(fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"1000","kind":"allocation"},{"budget_id":"%s","amount":"-200","kind":"withdrawal"}]}`, f.fund, f.fund))
	testdb.Require(t, err == nil, "valid entries: %v", err)
}

func TestLines_RejectsAutoDeductionInput(t *testing.T) {
	f := setup(t)
	_, err := f.draft(fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"-100","kind":"auto_deduction"}]}`, f.fund))
	wantApp(t, err, "invalid", "budget_entries[0].kind")
}

func TestLines_TransferCrossCurrencyNeedsRate(t *testing.T) {
	f := setup(t)
	twd := f.account("台幣帳戶", "TWD", accounts.TypeCash)
	usd := f.account("美元帳戶", "USD", accounts.TypeBrokerage)
	_, err := f.draft(fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"3200","amount_to":"100"}]}`, twd, usd))
	wantApp(t, err, "invalid", "transfers[0].fx_rate")
	_, err = f.draft(fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"1","amount_to":"1"}]}`, twd, twd))
	wantApp(t, err, "invalid", "transfers[0].to_account_id")
	_, err = f.draft(fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"3200","amount_to":"100","fx_rate":"32"}]}`, twd, usd))
	testdb.Require(t, err == nil, "with rate: %v", err)
}

func TestLines_DecimalPrecision(t *testing.T) {
	f := setup(t)
	a := f.account("美元甲", "USD", accounts.TypeCash)
	b := f.account("美元乙", "USD", accounts.TypeBrokerage)
	ev, err := f.draft(fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"22.9","amount_to":"22.9"}]}`, a, b))
	testdb.Require(t, err == nil, "create: %v", err)
	got, err := f.ev.Get(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	l := readLines(t, got)
	testdb.Require(t, len(l.Transfers) == 1 && l.Transfers[0].AmountFrom.String() == "22.9" && l.Transfers[0].AmountTo.String() == "22.9", "got %s", got.Payload["finance"])
}

func TestLines_BalanceLiabilityMustBePositive(t *testing.T) {
	f := setup(t)
	loan := f.account("房貸", "TWD", accounts.TypeLoan)
	_, err := f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"-100"}]}`, loan))
	wantApp(t, err, "invalid", "balances[0].amount")
	_, err = f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"100"}]}`, uuid.New()))
	wantApp(t, err, "invalid", "balances[0].account_id")
	_, err = f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1200000"}]}`, loan))
	testdb.Require(t, err == nil, "balance: %v", err)
}

func TestLines_RejectsAmendmentsAndUnknownFields(t *testing.T) {
	f := setup(t)
	_, err := f.draft(`{"amendments":[{}]}`)
	wantApp(t, err, "invalid", "amendments")
	_, err = f.draft(`{"bogus":[]}`)
	wantApp(t, err, "invalid", "payload.finance.bogus")
}

func TestLines_OtherUsersCategoryIsInvalid(t *testing.T) {
	f := setup(t)
	other := testdb.NewUser(t, f.ev.Pool)
	_, err := f.ev.CreateDraft(context.Background(), other, events.CreateInput{
		Kind: "general", OccurredOn: "2026-11-01",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(fmt.Sprintf(`{"expenses":[{"amount":"1","category_id":"%s"}]}`, f.food))},
	})
	wantApp(t, err, "invalid", "expenses[0].category_id")
}

func count(t *testing.T, f *fixture, table string, eventID uuid.UUID) int {
	t.Helper()
	var n int
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT count(*) FROM finance.`+table+` WHERE event_id=$1`, eventID).Scan(&n)
	})
	testdb.Require(t, err == nil, "count %s: %v", table, err)
	return n
}

func TestLines_ReplaceDraftSwapsLinesAndDeleteNeedsDraft(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ev, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s","tag_ids":["%s"]},{"amount":"20","category_id":"%s"}]}`, f.food, f.tag, f.food))
	testdb.Require(t, err == nil, "create: %v", err)
	testdb.Require(t, count(t, f, "expense_lines", ev.ID) == 2 && count(t, f, "expense_line_tags", ev.ID) == 1, "initial counts")

	got, err := f.ev.ReplaceDraft(ctx, f.uid, ev.ID, events.CreateInput{
		Kind: "general", OccurredOn: "2026-11-02",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(fmt.Sprintf(`{"incomes":[{"amount":"5","category_id":"%s"}]}`, f.pay))},
	})
	testdb.Require(t, err == nil, "replace: %v", err)
	l := readLines(t, got)
	testdb.Require(t, len(l.Expenses) == 0 && len(l.Incomes) == 1, "got %s", got.Payload["finance"])
	testdb.Require(t, count(t, f, "expense_lines", ev.ID) == 0 && count(t, f, "expense_line_tags", ev.ID) == 0, "old lines remain")

	// 事件不是草稿時，RLS 的 DELETE 政策讓明細刪不掉。
	err = db.WithUserTx(ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE core.events SET status='confirmed', confirmed_at=now() WHERE id=$1`, ev.ID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM finance.income_lines WHERE event_id=$1`, ev.ID)
		if err != nil {
			return err
		}
		testdb.Require(t, tag.RowsAffected() == 0, "deleted %d confirmed lines", tag.RowsAffected())
		return nil
	})
	testdb.Require(t, err == nil, "confirm+delete: %v", err)
	testdb.Require(t, count(t, f, "income_lines", ev.ID) == 1, "confirmed line deleted")
}

func TestHTTP_EventRoutes(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := do("POST", "/v1/categories", `{"kind":"expense","name":"餐飲"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "category = %d %s", rec.Code, rec.Body)
	var cat struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &cat)

	body := fmt.Sprintf(`{"kind":"general","occurred_on":"2026-11-01","payload":{"finance":{"expenses":[{"amount":"120","category_id":"%s"}]}}}`, cat.ID)
	rec = do("POST", "/v1/events", body)
	testdb.Require(t, rec.Code == http.StatusCreated, "create = %d %s", rec.Code, rec.Body)
	var ev events.Event
	testdb.Require(t, json.Unmarshal(rec.Body.Bytes(), &ev) == nil && ev.Status == "draft", "event %s", rec.Body)
	testdb.Require(t, strings.Contains(rec.Body.String(), `"amount":"120"`), "payload %s", rec.Body)

	rec = do("GET", "/v1/events/"+ev.ID.String(), "")
	testdb.Require(t, rec.Code == http.StatusOK, "get = %d %s", rec.Code, rec.Body)
	rec = do("PUT", "/v1/events/"+ev.ID.String(), `{"kind":"salary","occurred_on":"2026-11-02"}`)
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"expenses":[]`), "put = %d %s", rec.Code, rec.Body)
	rec = do("GET", "/v1/events?status=draft&kind=salary", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), ev.ID.String()), "list = %d %s", rec.Code, rec.Body)
	rec = do("POST", "/v1/events/"+ev.ID.String()+"/discard", "")
	testdb.Require(t, rec.Code == http.StatusNoContent, "discard = %d %s", rec.Code, rec.Body)
	rec = do("POST", "/v1/events/"+ev.ID.String()+"/discard", "")
	testdb.Require(t, rec.Code == http.StatusConflict, "discard again = %d %s", rec.Code, rec.Body)
	rec = do("GET", "/v1/events?limit=abc", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad limit = %d %s", rec.Code, rec.Body)
}

func TestLines_GetReturnsLineIDsAndRoundTrips(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	usd := f.account("美元帳戶", "USD", accounts.TypeCash)
	twd := f.account("台幣帳戶", "TWD", accounts.TypeCash)
	ev, err := f.draft(fmt.Sprintf(`{
		"expenses":[{"amount":"350","category_id":"%s","tag_ids":["%s"]}],
		"incomes":[{"amount":"100","category_id":"%s"}],
		"budget_entries":[{"budget_id":"%s","amount":"500","kind":"allocation"}],
		"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"10","amount_to":"320","fx_rate":"32"}],
		"balances":[{"account_id":"%s","amount":"1000"}]}`, f.food, f.tag, f.pay, f.fund, usd, twd, twd))
	testdb.Require(t, err == nil, "create: %v", err)

	got, err := f.ev.Get(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	l := readLines(t, got)
	ids := map[string]*uuid.UUID{
		"expense_lines": l.Expenses[0].ID, "income_lines": l.Incomes[0].ID, "budget_entries": l.BudgetEntries[0].ID,
		"transfers": l.Transfers[0].ID, "balance_snapshots": l.Balances[0].ID,
	}
	for table, id := range ids {
		var dbID uuid.UUID
		err := db.WithUserTx(ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT id FROM finance.`+table+` WHERE event_id=$1`, ev.ID).Scan(&dbID)
		})
		testdb.Require(t, err == nil, "query %s: %v", table, err)
		testdb.Require(t, id != nil && *id == dbID, "%s id %v, want %s", table, id, dbID)
	}

	// Get 的 payload 原樣 PUT 回去（id 為唯讀，輸入時忽略）。
	put, err := f.ev.ReplaceDraft(ctx, f.uid, ev.ID, events.CreateInput{Kind: got.Kind, OccurredOn: got.OccurredOn, Payload: got.Payload})
	testdb.Require(t, err == nil, "round-trip PUT: %v", err)
	pl := readLines(t, put)
	testdb.Require(t, len(pl.Expenses) == 1 && len(pl.Incomes) == 1 && len(pl.BudgetEntries) == 1 && len(pl.Transfers) == 1 && len(pl.Balances) == 1,
		"after PUT %s", put.Payload["finance"])
	testdb.Require(t, count(t, f, "expense_lines", ev.ID) == 1, "duplicate rows after PUT")
}

// 已確認的事件不能被改回草稿，因此也無法繞過 DELETE 政策刪除明細；已作廢的事件同樣不能再修改。
func TestLines_ConfirmedEventCannotRevertToDraft(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ev, err := f.draft(fmt.Sprintf(`{"incomes":[{"amount":"5","category_id":"%s"}]}`, f.pay))
	testdb.Require(t, err == nil, "create: %v", err)
	_, err = f.ev.Confirm(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)

	wantStateErr := func(err error) {
		t.Helper()
		var pe *pgconn.PgError
		testdb.Require(t, errors.As(err, &pe) && pe.Code == "55000", "want SQLSTATE 55000, got %v", err)
	}
	err = db.WithUserTx(ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE core.events SET status='draft', confirmed_at=NULL WHERE id=$1`, ev.ID)
		return err
	})
	wantStateErr(err)
	err = db.WithUserTx(ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE core.events SET note='x' WHERE id=$1`, ev.ID)
		return err
	})
	wantStateErr(err)
	err = db.WithUserTx(ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM finance.income_lines WHERE event_id=$1`, ev.ID)
		if err == nil && tag.RowsAffected() != 0 {
			return fmt.Errorf("deleted %d confirmed lines", tag.RowsAffected())
		}
		return err
	})
	testdb.Require(t, err == nil, "delete: %v", err)
	testdb.Require(t, count(t, f, "income_lines", ev.ID) == 1, "confirmed line deleted")

	// 已作廢的草稿不能復活。
	d, err := f.draft(fmt.Sprintf(`{"incomes":[{"amount":"5","category_id":"%s"}]}`, f.pay))
	testdb.Require(t, err == nil, "create: %v", err)
	testdb.Require(t, f.ev.Discard(ctx, f.uid, d.ID) == nil, "discard")
	err = db.WithUserTx(ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE core.events SET status='draft' WHERE id=$1`, d.ID)
		return err
	})
	wantStateErr(err)
	// 草稿確認時必須帶 confirmed_at。
	d2, err := f.draft(fmt.Sprintf(`{"incomes":[{"amount":"5","category_id":"%s"}]}`, f.pay))
	testdb.Require(t, err == nil, "create: %v", err)
	err = db.WithUserTx(ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE core.events SET status='confirmed' WHERE id=$1`, d2.ID)
		return err
	})
	wantStateErr(err)
}

// 金額絕對值必須小於 1e14（numeric(18,4) 的整數位上限），超過回 invalid 而不是 500。
func TestLines_RejectsAmountsBeyondColumnRange(t *testing.T) {
	f := setup(t)
	twd := f.account("台幣", "TWD", accounts.TypeCash)
	usd := f.account("美元", "USD", accounts.TypeCash)
	_, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"100000000000000","category_id":"%s"}]}`, f.food))
	wantApp(t, err, "invalid", "expenses[0].amount")
	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"-100000000000000","category_id":"%s"}]}`, f.food))
	wantApp(t, err, "invalid", "expenses[0].amount")
	_, err = f.draft(fmt.Sprintf(`{"incomes":[{"amount":"100000000000000","category_id":"%s"}]}`, f.pay))
	wantApp(t, err, "invalid", "incomes[0].amount")
	_, err = f.draft(fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"100000000000000","kind":"move"}]}`, f.fund))
	wantApp(t, err, "invalid", "budget_entries[0].amount")
	_, err = f.draft(fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"100000000000000","amount_to":"1","fx_rate":"1"}]}`, twd, usd))
	wantApp(t, err, "invalid", "transfers[0].amount_from")
	_, err = f.draft(fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"1","amount_to":"100000000000000","fx_rate":"1"}]}`, twd, usd))
	wantApp(t, err, "invalid", "transfers[0].amount_to")
	_, err = f.draft(fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"1","amount_to":"1","fx_rate":"10000000000"}]}`, twd, usd))
	wantApp(t, err, "invalid", "transfers[0].fx_rate")
	_, err = f.draft(fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"100000000000000"}]}`, twd))
	wantApp(t, err, "invalid", "balances[0].amount")
	// 上限內的最大值可以寫入。
	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"99999999999999.99","category_id":"%s"}]}`, f.food))
	testdb.Require(t, err == nil, "max amount: %v", err)

	// 修改提案沿用同一套驗證。
	ev, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"}]}`, f.food))
	testdb.Require(t, err == nil, "draft: %v", err)
	_, err = f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	_, err = f.amendDraft("2026-11-15", one("expense_line", f.lineID("expense_lines", ev.ID, ""), "update", `{"amount":"100000000000000"}`))
	wantApp(t, err, "invalid", "amendments[0].set.amount")
}

func basket(typ accounts.Type) *string {
	if typ != accounts.TypeBrokerage {
		return nil
	}
	m := accounts.BasketHoldings
	return &m
}

func TestDecodeLines_LimitsTotalLines(t *testing.T) {
	line := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = `{"amount":"1","category_id":"00000000-0000-0000-0000-000000000001"}`
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	// 各陣列合計剛好 200 筆可以解碼。
	ok := fmt.Sprintf(`{"expenses":%s,"incomes":%s}`, line(150), line(finance.MaxLinesPerEvent-150))
	l, err := finance.DecodeLines(json.RawMessage(ok))
	if err != nil || len(l.Expenses)+len(l.Incomes) != finance.MaxLinesPerEvent {
		t.Fatalf("at limit: %v", err)
	}
	over := fmt.Sprintf(`{"expenses":%s,"incomes":%s}`, line(150), line(finance.MaxLinesPerEvent-149))
	_, err = finance.DecodeLines(json.RawMessage(over))
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Code != "invalid" || !strings.Contains(ae.Message, "200") {
		t.Fatalf("over limit: want invalid mentioning 200, got %v", err)
	}
}

// budgetIn 建立指定幣別的預算分類。
func (f *fixture) budgetIn(name, currency string) uuid.UUID {
	f.t.Helper()
	c, err := f.cat.Create(context.Background(), f.uid, categories.CreateInput{Kind: categories.KindBudget, Name: name, Currency: &currency})
	testdb.Require(f.t, err == nil, "create budget: %v", err)
	return c.ID
}

func TestWriteDraft_ExpenseCurrencyDefaultsTWD(t *testing.T) {
	f := setup(t)
	ev, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s"}]}`, f.food))
	testdb.Require(t, err == nil, "draft: %v", err)
	l := readLines(t, ev)
	testdb.Require(t, len(l.Expenses) == 1 && l.Expenses[0].Currency == "TWD", "currency %+v", l.Expenses)

	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s","currency":"JPY"}]}`, f.food))
	wantApp(t, err, "invalid", "expenses[0].currency")
}

func TestWriteDraft_USDExpenseToTWDBudgetRejected(t *testing.T) {
	f := setup(t)
	f.rule(f.food, f.fund, "2026-01-01")
	_, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"50","category_id":"%s","currency":"USD"}]}`, f.food))
	wantApp(t, err, "invalid", "expenses[0].currency")
	var ae *apperr.Error
	errors.As(err, &ae)
	want := "支出幣別 USD 與預算「生活費」的幣別 TWD 不同；請指定同幣別的預算，或以預算的幣別記錄"
	testdb.Require(t, ae.Message == want, "message %q", ae.Message)
}

func TestWriteDraft_USDExpenseWithUSDOverride(t *testing.T) {
	f := setup(t)
	usd := f.budgetIn("美元旅遊", "USD")
	f.rule(f.food, f.fund, "2026-01-01")
	ev, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"50","category_id":"%s","currency":"USD","budget_override_id":"%s"}]}`, f.food, usd))
	testdb.Require(t, err == nil, "draft: %v", err)
	testdb.Require(t, readLines(t, ev).Expenses[0].Currency == "USD", "currency %+v", readLines(t, ev).Expenses)
	_, err = f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	wantOneDeduction(t, f.deductions(ev.ID), usd, "-50")
}

func TestWriteDraft_USDExpenseNoBudget(t *testing.T) {
	f := setup(t)
	ev, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"50","category_id":"%s","currency":"USD"}]}`, f.food))
	testdb.Require(t, err == nil, "draft: %v", err)
	testdb.Require(t, readLines(t, ev).Expenses[0].Currency == "USD", "currency %+v", readLines(t, ev).Expenses)
	_, err = f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	testdb.Require(t, len(f.deductions(ev.ID)) == 0, "unexpected deductions %+v", f.deductions(ev.ID))
}

func TestWriteDraft_IncomeCurrencyFromAccount(t *testing.T) {
	f := setup(t)
	usdAcct := f.account("美元帳戶", "USD", accounts.TypeCash)
	ev, err := f.draft(fmt.Sprintf(`{"incomes":[{"amount":"100","category_id":"%s","account_id":"%s"}]}`, f.pay, usdAcct))
	testdb.Require(t, err == nil, "draft: %v", err)
	testdb.Require(t, readLines(t, ev).Incomes[0].Currency == "USD", "currency %+v", readLines(t, ev).Incomes)

	_, err = f.draft(fmt.Sprintf(`{"incomes":[{"amount":"100","category_id":"%s","account_id":"%s","currency":"TWD"}]}`, f.pay, usdAcct))
	wantApp(t, err, "invalid", "incomes[0].currency")

	ev, err = f.draft(fmt.Sprintf(`{"incomes":[{"amount":"100","category_id":"%s"}]}`, f.pay))
	testdb.Require(t, err == nil, "draft: %v", err)
	testdb.Require(t, readLines(t, ev).Incomes[0].Currency == "TWD", "currency %+v", readLines(t, ev).Incomes)
}

func TestReadLines_BudgetEntryCurrencyFromBudget(t *testing.T) {
	f := setup(t)
	usd := f.budgetIn("美元旅遊", "USD")
	ev, err := f.draft(fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"100","kind":"allocation"},{"budget_id":"%s","amount":"30","kind":"allocation"}]}`, f.fund, usd))
	testdb.Require(t, err == nil, "draft: %v", err)
	l := readLines(t, ev)
	testdb.Require(t, len(l.BudgetEntries) == 2 && l.BudgetEntries[0].Currency == "TWD" && l.BudgetEntries[1].Currency == "USD", "entries %+v", l.BudgetEntries)
}

func TestDecodeLinesUnknownNestedField(t *testing.T) {
	_, err := finance.DecodeLines(json.RawMessage(`{"expenses":[{},{},{"foo":1}]}`))
	ae, ok := errors.AsType[*apperr.Error](err)
	if !ok || ae.Code != "invalid" || ae.Field != "payload.finance.expenses[2].foo" {
		t.Fatalf("want invalid/payload.finance.expenses[2].foo, got %#v", err)
	}
	if ae.Message != "不支援的欄位 foo" {
		t.Fatalf("message: %s", ae.Message)
	}
}
