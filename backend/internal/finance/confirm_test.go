package finance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/auth/authtest"
	"keel/internal/core/events"
	"keel/internal/finance/accounts"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
)

func (f *fixture) rules() *budgetrules.Service { return &budgetrules.Service{Pool: f.ev.Pool} }

func (f *fixture) rule(expense, budget uuid.UUID, from string) budgetrules.Rule {
	f.t.Helper()
	r, err := f.rules().Create(context.Background(), f.uid, expense, budget, from)
	testdb.Require(f.t, err == nil, "create rule: %v", err)
	return r
}

func (f *fixture) child(kind categories.Kind, name string, parent uuid.UUID) uuid.UUID {
	f.t.Helper()
	c, err := f.cat.Create(context.Background(), f.uid, categories.CreateInput{Kind: kind, Name: name, ParentID: &parent})
	testdb.Require(f.t, err == nil, "create child category: %v", err)
	return c.ID
}

func (f *fixture) draftOn(kind, on, lines string) events.Event {
	f.t.Helper()
	ev, err := f.ev.CreateDraft(context.Background(), f.uid, events.CreateInput{
		Kind: kind, OccurredOn: on,
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	testdb.Require(f.t, err == nil, "create draft: %v", err)
	return ev
}

type deduction struct {
	budget  uuid.UUID
	amount  decimal.Decimal
	line    uuid.UUID
	ruleID  *uuid.UUID
	eventID uuid.UUID
}

func (f *fixture) deductions(eventID uuid.UUID) []deduction {
	f.t.Helper()
	var out []deduction
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(),
			`SELECT budget_id, amount, expense_line_id, rule_id, event_id FROM finance.budget_entries
			 WHERE event_id=$1 AND kind='auto_deduction' ORDER BY position`, eventID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d deduction
			if err := rows.Scan(&d.budget, &d.amount, &d.line, &d.ruleID, &d.eventID); err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	testdb.Require(f.t, err == nil, "deductions: %v", err)
	return out
}

func wantOneDeduction(t *testing.T, ds []deduction, budget uuid.UUID, amount string) deduction {
	t.Helper()
	testdb.Require(t, len(ds) == 1, "want 1 auto_deduction, got %d %+v", len(ds), ds)
	testdb.Require(t, ds[0].budget == budget && ds[0].amount.Equal(decimal.RequireFromString(amount)),
		"want budget %s amount %s, got %s %s", budget, amount, ds[0].budget, ds[0].amount)
	return ds[0]
}

func salaryLines(f *fixture, income string, allocations ...string) string {
	var parts []string
	for _, a := range allocations {
		parts = append(parts, fmt.Sprintf(`{"budget_id":"%s","amount":"%s","kind":"allocation"}`, f.fund, a))
	}
	return fmt.Sprintf(`{"incomes":[{"amount":"%s","category_id":"%s"}],"budget_entries":[%s]}`, income, f.pay, strings.Join(parts, ","))
}

func TestConfirm_SalaryAllocationsMustMatch(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ok := f.draftOn("salary", "2026-11-05", salaryLines(f, "59815", "11000", "28815", "20000"))
	got, err := f.ev.Confirm(ctx, f.uid, ok.ID)
	testdb.Require(t, err == nil, "confirm balanced salary: %v", err)
	testdb.Require(t, got.Status == "confirmed" && got.ConfirmedAt != nil, "got %+v", got)

	bad := f.draftOn("salary", "2026-11-05", salaryLines(f, "59815", "11000", "28815", "19000"))
	_, err = f.ev.Confirm(ctx, f.uid, bad.ID)
	wantApp(t, err, "invalid", "budget_entries")
	msg := err.(*apperr.Error).Message
	testdb.Require(t, strings.Contains(msg, "58,815") && strings.Contains(msg, "59,815"), "message %q", msg)
}

func TestConfirm_MovesMustSumToZero(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	invest := f.category(categories.KindBudget, "投資儲蓄")
	fun := f.category(categories.KindBudget, "娛樂學習")
	moves := func(to string) string {
		return fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"-5000","kind":"move"},{"budget_id":"%s","amount":"%s","kind":"move"}]}`, invest, fun, to)
	}
	ok := f.draftOn("general", "2026-11-05", moves("5000"))
	_, err := f.ev.Confirm(ctx, f.uid, ok.ID)
	testdb.Require(t, err == nil, "confirm balanced moves: %v", err)

	bad := f.draftOn("general", "2026-11-05", moves("4000"))
	_, err = f.ev.Confirm(ctx, f.uid, bad.ID)
	wantApp(t, err, "invalid", "budget_entries")
	msg := err.(*apperr.Error).Message
	testdb.Require(t, strings.Contains(msg, "-1,000"), "message %q", msg)
}

func TestConfirm_CreatesAutoDeductionFromRule(t *testing.T) {
	f := setup(t)
	counsel := f.category(categories.KindExpense, "諮商")
	invest := f.category(categories.KindBudget, "投資儲蓄")
	r := f.rule(counsel, invest, "2026-01-01")
	ev := f.draftOn("general", "2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"2500","category_id":"%s"}]}`, counsel))
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	d := wantOneDeduction(t, f.deductions(ev.ID), invest, "-2500")
	testdb.Require(t, d.ruleID != nil && *d.ruleID == r.ID, "rule_id = %v, want %s", d.ruleID, r.ID)

	// auto_deduction 由系統產生，不出現在讀回的 payload 中。
	got, err := f.ev.Get(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	testdb.Require(t, len(readLines(t, got).BudgetEntries) == 0, "payload %s", got.Payload["finance"])
}

func TestConfirm_RefundAddsBackToBudget(t *testing.T) {
	f := setup(t)
	daily := f.category(categories.KindExpense, "日用雜支")
	living := f.category(categories.KindBudget, "生活伙食")
	f.rule(daily, living, "2026-01-01")
	ev := f.draftOn("general", "2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"-300","category_id":"%s"}]}`, daily))
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	wantOneDeduction(t, f.deductions(ev.ID), living, "300")
}

func TestConfirm_RuleEffectiveDateRespected(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	meal := f.category(categories.KindExpense, "伙食")
	living := f.category(categories.KindBudget, "生活伙食")
	fun := f.category(categories.KindBudget, "娛樂學習")
	f.rule(meal, living, "2026-01-01")
	f.rule(meal, fun, "2026-10-01")
	line := fmt.Sprintf(`{"expenses":[{"amount":"180","category_id":"%s"}]}`, meal)

	sep := f.draftOn("general", "2026-09-30", line)
	_, err := f.ev.Confirm(ctx, f.uid, sep.ID)
	testdb.Require(t, err == nil, "confirm 9/30: %v", err)
	wantOneDeduction(t, f.deductions(sep.ID), living, "-180")

	oct := f.draftOn("general", "2026-10-01", line)
	_, err = f.ev.Confirm(ctx, f.uid, oct.ID)
	testdb.Require(t, err == nil, "confirm 10/01: %v", err)
	wantOneDeduction(t, f.deductions(oct.ID), fun, "-180")
}

func TestConfirm_FallsBackToParentCategoryRule(t *testing.T) {
	f := setup(t)
	life := f.category(categories.KindExpense, "生活")
	medical := f.child(categories.KindExpense, "醫療", life)
	living := f.category(categories.KindBudget, "生活伙食")
	r := f.rule(life, living, "2026-01-01")
	ev := f.draftOn("general", "2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"650","category_id":"%s"}]}`, medical))
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	d := wantOneDeduction(t, f.deductions(ev.ID), living, "-650")
	testdb.Require(t, d.ruleID != nil && *d.ruleID == r.ID, "rule_id = %v", d.ruleID)
}

func TestConfirm_OverrideBeatsRule(t *testing.T) {
	f := setup(t)
	counsel := f.category(categories.KindExpense, "諮商")
	invest := f.category(categories.KindBudget, "投資儲蓄")
	fun := f.category(categories.KindBudget, "娛樂學習")
	f.rule(counsel, invest, "2026-01-01")
	ev := f.draftOn("general", "2026-09-01",
		fmt.Sprintf(`{"expenses":[{"amount":"2500","category_id":"%s","budget_override_id":"%s"}]}`, counsel, fun))
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	d := wantOneDeduction(t, f.deductions(ev.ID), fun, "-2500")
	testdb.Require(t, d.ruleID == nil, "override should have no rule_id, got %v", d.ruleID)
}

func TestConfirm_NoRuleNoDeduction(t *testing.T) {
	f := setup(t)
	ev := f.draftOn("general", "2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"120","category_id":"%s"}]}`, f.food))
	got, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil && got.Status == "confirmed", "confirm: %v %+v", err, got)
	testdb.Require(t, len(f.deductions(ev.ID)) == 0, "unexpected deductions %+v", f.deductions(ev.ID))
}

func TestConfirm_TwiceIsConflictAndNoDuplicateDeduction(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.rule(f.food, f.fund, "2026-01-01")
	ev := f.draftOn("general", "2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"120","category_id":"%s"}]}`, f.food))

	const n = 2
	start := make(chan struct{})
	errs := make([]error, n)
	var ready, done sync.WaitGroup
	ready.Add(n)
	done.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer done.Done()
			ready.Done()
			<-start
			_, errs[i] = f.ev.Confirm(ctx, f.uid, ev.ID)
		}(i)
	}
	ready.Wait()
	close(start)
	done.Wait()

	var okCount, conflicts int
	for _, err := range errs {
		if err == nil {
			okCount++
			continue
		}
		ae, isApp := err.(*apperr.Error)
		testdb.Require(t, isApp && ae.Code == "conflict", "unexpected error %v", err)
		conflicts++
	}
	testdb.Require(t, okCount == 1 && conflicts == 1, "ok=%d conflicts=%d errs=%v", okCount, conflicts, errs)
	wantOneDeduction(t, f.deductions(ev.ID), f.fund, "-120")

	// 之後再確認一次仍是 conflict，也不會多出扣款。
	_, err := f.ev.Confirm(ctx, f.uid, ev.ID)
	wantApp(t, err, "conflict", "")
	testdb.Require(t, len(f.deductions(ev.ID)) == 1, "deductions after third confirm: %d", len(f.deductions(ev.ID)))
}

func TestConfirm_ValidationFailureLeavesDraft(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.rule(f.food, f.fund, "2026-01-01")
	lines := fmt.Sprintf(`{"incomes":[{"amount":"59815","category_id":"%s"}],
		"budget_entries":[{"budget_id":"%s","amount":"50000","kind":"allocation"}],
		"expenses":[{"amount":"120","category_id":"%s"}]}`, f.pay, f.fund, f.food)
	ev := f.draftOn("salary", "2026-11-05", lines)
	_, err := f.ev.Confirm(ctx, f.uid, ev.ID)
	wantApp(t, err, "invalid", "budget_entries")

	got, err := f.ev.Get(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil && got.Status == "draft" && got.ConfirmedAt == nil, "after failed confirm: %v %+v", err, got)
	testdb.Require(t, len(f.deductions(ev.ID)) == 0, "deductions left behind: %+v", f.deductions(ev.ID))
}

// 草稿建立後才封存的分類屬於原本就引用，確認時不擋。
func TestConfirm_AllowsCategoryArchivedAfterDraft(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ev := f.draftOn("general", "2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"120","category_id":"%s"}]}`, f.food))
	_, err := f.cat.Archive(ctx, f.uid, f.food)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = f.ev.Confirm(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
}

func TestConfirm_DiscardedIsConflictMissingIsNotFound(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	ev := f.draftOn("general", "2026-09-01", `{}`)
	testdb.Require(t, f.ev.Discard(ctx, f.uid, ev.ID) == nil, "discard")
	_, err := f.ev.Confirm(ctx, f.uid, ev.ID)
	wantApp(t, err, "conflict", "")
	_, err = f.ev.Confirm(ctx, f.uid, uuid.New())
	wantApp(t, err, "not_found", "")
}

func TestHTTP_BudgetRulesAndConfirm(t *testing.T) {
	pool := testdb.New(t)
	h := server.New(pool, authtest.Verifier{})
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test:alice")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	id := func(rec *httptest.ResponseRecorder) string {
		var v struct{ ID string }
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		return v.ID
	}
	rec := do("POST", "/v1/categories", `{"kind":"expense","name":"諮商"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "expense category = %d %s", rec.Code, rec.Body)
	exp := id(rec)
	rec = do("POST", "/v1/categories", `{"kind":"budget","name":"投資儲蓄"}`)
	testdb.Require(t, rec.Code == http.StatusCreated, "budget category = %d %s", rec.Code, rec.Body)
	bud := id(rec)

	rule := fmt.Sprintf(`{"expense_category_id":"%s","budget_id":"%s","effective_from":"2026-01-01"}`, exp, bud)
	rec = do("POST", "/v1/budget-rules", rule)
	testdb.Require(t, rec.Code == http.StatusCreated && strings.Contains(rec.Body.String(), `"effective_from":"2026-01-01"`), "create rule = %d %s", rec.Code, rec.Body)
	rec = do("POST", "/v1/budget-rules", rule)
	testdb.Require(t, rec.Code == http.StatusConflict, "duplicate rule = %d %s", rec.Code, rec.Body)
	rec = do("GET", "/v1/budget-rules", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), bud), "list rules = %d %s", rec.Code, rec.Body)

	body := fmt.Sprintf(`{"kind":"general","occurred_on":"2026-09-01","payload":{"finance":{"expenses":[{"amount":"2500","category_id":"%s"}]}}}`, exp)
	rec = do("POST", "/v1/events", body)
	testdb.Require(t, rec.Code == http.StatusCreated, "create event = %d %s", rec.Code, rec.Body)
	ev := id(rec)
	rec = do("POST", "/v1/events/"+ev+"/confirm", "")
	testdb.Require(t, rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"status":"confirmed"`), "confirm = %d %s", rec.Code, rec.Body)
	rec = do("POST", "/v1/events/"+ev+"/confirm", "")
	testdb.Require(t, rec.Code == http.StatusConflict, "confirm again = %d %s", rec.Code, rec.Body)
	rec = do("POST", "/v1/events/not-a-uuid/confirm", "")
	testdb.Require(t, rec.Code == http.StatusBadRequest, "bad id = %d %s", rec.Code, rec.Body)
}

// 草稿時規則指向美元預算；草稿後新增同日生效、指向台幣預算的規則，確認時重新檢查而失敗。
func TestConfirm_RuleChangedToOtherCurrency(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	usd := f.budgetIn("美元旅遊", "USD")
	f.rule(f.food, usd, "2026-01-01")
	ev := f.draftOn("general", "2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"50","category_id":"%s","currency":"USD"}]}`, f.food))
	f.rule(f.food, f.fund, "2026-09-01")
	_, err := f.ev.Confirm(ctx, f.uid, ev.ID)
	wantApp(t, err, "invalid", "expenses[0].currency")

	got, err := f.ev.Get(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil && got.Status == "draft", "after failed confirm: %v %+v", err, got)
	testdb.Require(t, len(f.deductions(ev.ID)) == 0, "deductions left behind: %+v", f.deductions(ev.ID))
}

func (f *fixture) moveDraft(legs ...[2]string) events.Event {
	f.t.Helper()
	var parts []string
	for _, l := range legs {
		parts = append(parts, fmt.Sprintf(`{"budget_id":"%s","amount":"%s","kind":"move"}`, l[0], l[1]))
	}
	return f.draftOn("general", "2026-11-05", `{"budget_entries":[`+strings.Join(parts, ",")+`]}`)
}

func (f *fixture) budgetSum(budget uuid.UUID) decimal.Decimal {
	f.t.Helper()
	var sum decimal.Decimal
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(),
			`SELECT coalesce(sum(amount), 0) FROM finance.budget_entries WHERE budget_id=$1 AND voided_at IS NULL`, budget).Scan(&sum)
	})
	testdb.Require(f.t, err == nil, "budget sum: %v", err)
	return sum
}

func TestConfirm_MoveSingleCurrencyMustZero(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindBudget, "甲")
	b := f.category(categories.KindBudget, "乙")
	ev := f.moveDraft([2]string{a.String(), "-1000"}, [2]string{b.String(), "900"})
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	wantApp(t, err, "invalid", "budget_entries")
	testdb.Require(t, contains(err, "預算移轉合計應為 0，目前為 -100 元"), "message %v", err)
}

func TestConfirm_MoveTWDToUSD(t *testing.T) {
	f := setup(t)
	twd := f.category(categories.KindBudget, "台幣預算")
	usd := f.budgetIn("美元預算", "USD")
	ev := f.moveDraft([2]string{twd.String(), "-32000"}, [2]string{usd.String(), "1000"})
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(t, err == nil, "confirm fx move: %v", err)
	testdb.Require(t, f.budgetSum(twd).Equal(decimal.NewFromInt(-32000)) && f.budgetSum(usd).Equal(decimal.NewFromInt(1000)),
		"balances twd=%s usd=%s", f.budgetSum(twd), f.budgetSum(usd))
}

func TestConfirm_MoveMixedSigns(t *testing.T) {
	f := setup(t)
	twd := f.category(categories.KindBudget, "台幣預算")
	usd := f.budgetIn("美元預算", "USD")
	ev := f.moveDraft([2]string{twd.String(), "-32000"}, [2]string{usd.String(), "1000"}, [2]string{usd.String(), "-10"})
	_, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	wantApp(t, err, "invalid", "budget_entries")
	testdb.Require(t, contains(err, "只能同方向"), "message %v", err)
}

func TestConfirm_SalaryPerCurrency(t *testing.T) {
	f := setup(t)
	usdAcct := f.account("美元帳戶", "USD", accounts.TypeCash)
	usdBudget := f.budgetIn("美元預算", "USD")
	lines := func(usdAlloc string) string {
		return fmt.Sprintf(`{"incomes":[{"amount":"50000","category_id":"%s"},{"amount":"100","category_id":"%s","account_id":"%s"}],
			"budget_entries":[{"budget_id":"%s","amount":"50000","kind":"allocation"},{"budget_id":"%s","amount":"%s","kind":"allocation"}]}`,
			f.pay, f.pay, usdAcct, f.fund, usdBudget, usdAlloc)
	}
	ok := f.draftOn("salary", "2026-11-05", lines("100"))
	_, err := f.ev.Confirm(context.Background(), f.uid, ok.ID)
	testdb.Require(t, err == nil, "confirm per-currency salary: %v", err)

	bad := f.draftOn("salary", "2026-11-05", lines("90"))
	_, err = f.ev.Confirm(context.Background(), f.uid, bad.ID)
	wantApp(t, err, "invalid", "budget_entries")
	testdb.Require(t, contains(err, "90 USD"), "message %v", err)
}
