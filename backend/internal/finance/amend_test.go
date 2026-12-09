package finance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

// confirmed 建立並確認一筆一般事件，回傳事件。
func (f *fixture) confirmed(on, lines string) events.Event {
	f.t.Helper()
	ev := f.draftOn("general", on, lines)
	got, err := f.ev.Confirm(context.Background(), f.uid, ev.ID)
	testdb.Require(f.t, err == nil, "confirm: %v", err)
	return got
}

// lineID 回傳事件在指定明細表中的第一筆 id。
func (f *fixture) lineID(table string, eventID uuid.UUID, extra string) uuid.UUID {
	f.t.Helper()
	var id uuid.UUID
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(),
			`SELECT id FROM finance.`+table+` WHERE event_id=$1 `+extra+` ORDER BY position LIMIT 1`, eventID).Scan(&id)
	})
	testdb.Require(f.t, err == nil, "line id %s: %v", table, err)
	return id
}

func (f *fixture) amendDraft(on, amendments string) (events.Event, error) {
	return f.ev.CreateDraft(context.Background(), f.uid, events.CreateInput{
		Kind: "amendment", OccurredOn: on, Note: "修正金額", Source: events.Source{Type: "chat", Ref: "conv-1"},
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(`{"amendments":` + amendments + `}`)},
	})
}

func (f *fixture) mustAmendDraft(on, amendments string) events.Event {
	f.t.Helper()
	ev, err := f.amendDraft(on, amendments)
	testdb.Require(f.t, err == nil, "amendment draft: %v", err)
	return ev
}

func one(target string, id uuid.UUID, action, set string) string {
	if set == "" {
		return fmt.Sprintf(`[{"target":"%s","target_id":"%s","action":"%s"}]`, target, id, action)
	}
	return fmt.Sprintf(`[{"target":"%s","target_id":"%s","action":"%s","set":%s}]`, target, id, action, set)
}

// liveDeductions 回傳某筆支出未作廢的 auto_deduction。
func (f *fixture) liveDeductions(lineID uuid.UUID) []deduction {
	f.t.Helper()
	var out []deduction
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(),
			`SELECT budget_id, amount, expense_line_id, rule_id, event_id FROM finance.budget_entries
			 WHERE expense_line_id=$1 AND kind='auto_deduction' AND voided_at IS NULL`, lineID)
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
	testdb.Require(f.t, err == nil, "live deductions: %v", err)
	return out
}

func (f *fixture) expenseAmount(lineID uuid.UUID) (decimal.Decimal, bool) {
	f.t.Helper()
	var amt decimal.Decimal
	var voided bool
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(),
			`SELECT amount, voided_at IS NOT NULL FROM finance.expense_lines WHERE id=$1`, lineID).Scan(&amt, &voided)
	})
	testdb.Require(f.t, err == nil, "expense amount: %v", err)
	return amt, voided
}

type change struct {
	table         string
	target        uuid.UUID
	before, after map[string]any
}

func (f *fixture) changes(eventID uuid.UUID) []change {
	f.t.Helper()
	var out []change
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(),
			`SELECT target_table, target_id, before, after FROM core.record_changes WHERE event_id=$1 ORDER BY changed_at, id`, eventID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c change
			if err := rows.Scan(&c.table, &c.target, &c.before, &c.after); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	testdb.Require(f.t, err == nil, "record changes: %v", err)
	return out
}

func TestAmend_ExpenseAmountRecomputesDeduction(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.rule(f.food, f.fund, "2026-01-01")
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")
	wantOneDeduction(t, f.liveDeductions(line), f.fund, "-350")

	am := f.mustAmendDraft("2026-11-15", one("expense_line", line, "update", `{"amount":"380"}`))
	got, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil && got.Status == "confirmed", "confirm amendment: %v", err)

	amt, voided := f.expenseAmount(line)
	testdb.Require(t, amt.Equal(decimal.RequireFromString("380")) && !voided, "expense now %s voided=%v", amt, voided)
	d := wantOneDeduction(t, f.liveDeductions(line), f.fund, "-380")
	testdb.Require(t, d.eventID == exp.ID, "deduction event %s, want expense event %s", d.eventID, exp.ID)
	testdb.Require(t, len(f.deductions(exp.ID)) == 2, "want old (voided) + new deduction, got %d", len(f.deductions(exp.ID)))
	testdb.Require(t, len(f.deductions(am.ID)) == 0, "deduction attached to amendment event")
}

func TestAmend_VoidExpenseVoidsDeduction(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.rule(f.food, f.fund, "2026-01-01")
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s","tag_ids":["%s"]}]}`, f.food, f.tag))
	line := f.lineID("expense_lines", exp.ID, "")

	am := f.mustAmendDraft("2026-11-15", one("expense_line", line, "void", ""))
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm void: %v", err)

	_, voided := f.expenseAmount(line)
	testdb.Require(t, voided, "expense not voided")
	testdb.Require(t, len(f.liveDeductions(line)) == 0, "deduction still live: %+v", f.liveDeductions(line))
	orig, err := f.ev.Get(ctx, f.uid, exp.ID)
	testdb.Require(t, err == nil && len(readLines(t, orig).Expenses) == 0, "original event still shows expense: %s", orig.Payload["finance"])

	cs := f.changes(am.ID)
	testdb.Require(t, len(cs) == 1 && cs[0].before["voided_at"] == nil && cs[0].after["voided_at"] != nil, "changes %+v", cs)
}

func TestAmend_RecordsBeforeAfter(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","merchant":"全聯","category_id":"%s"}]}`, f.food))
	// 修改目標的 id 由 Get 讀回的明細取得。
	testdb.Require(t, len(readLines(t, exp).Expenses) == 1 && readLines(t, exp).Expenses[0].ID != nil, "no line id in %s", exp.Payload["finance"])
	line := *readLines(t, exp).Expenses[0].ID
	testdb.Require(t, line == f.lineID("expense_lines", exp.ID, ""), "line id mismatch")
	am := f.mustAmendDraft("2026-11-15", one("expense_line", line, "update", `{"amount":"380"}`))
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)

	cs := f.changes(am.ID)
	testdb.Require(t, len(cs) == 1, "want 1 record_change, got %d", len(cs))
	c := cs[0]
	testdb.Require(t, c.table == "finance.expense_lines" && c.target == line, "target %s %s", c.table, c.target)
	testdb.Require(t, c.before["amount"] == "350" && c.after["amount"] == "380", "before %v after %v", c.before, c.after)
	testdb.Require(t, c.before["merchant"] == "全聯" && c.after["merchant"] == "全聯", "merchant before %v after %v", c.before, c.after)
	_, hasEvent := c.after["event_id"]
	testdb.Require(t, !hasEvent, "snapshot should only hold whitelisted fields: %v", c.after)

	// 修改提案事件本身記錄原因與來源對話，並可讀回修改項目。
	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	testdb.Require(t, got.Note == "修正金額" && got.Source.Type == "chat" && got.Source.Ref == "conv-1", "event %+v", got)
	l := readLines(t, got)
	testdb.Require(t, len(l.Amendments) == 1 && l.Amendments[0].TargetID == line, "amendments %s", got.Payload["finance"])
}

func TestAmend_DraftDoesNotChangeData(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.rule(f.food, f.fund, "2026-01-01")
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")

	am := f.mustAmendDraft("2026-11-15", one("expense_line", line, "update", `{"amount":"380"}`))
	amt, voided := f.expenseAmount(line)
	testdb.Require(t, amt.Equal(decimal.RequireFromString("350")) && !voided, "expense changed by draft: %s", amt)
	wantOneDeduction(t, f.liveDeductions(line), f.fund, "-350")
	testdb.Require(t, len(f.changes(am.ID)) == 0, "record_changes written for draft")

	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	l := readLines(t, got)
	testdb.Require(t, len(l.Amendments) == 1, "amendments %s", got.Payload["finance"])
	a := l.Amendments[0]
	testdb.Require(t, a.Target == "expense_line" && a.TargetID == line && a.Action == "update", "amendment %+v", a)
	var amount decimal.Decimal
	testdb.Require(t, json.Unmarshal(a.Set["amount"], &amount) == nil && amount.Equal(decimal.RequireFromString("380")), "set %s", a.Set["amount"])
	// 確認前可以看到目標目前的值（修改前）。
	testdb.Require(t, a.Current["amount"] == "350" && a.Current["voided_at"] == nil, "current %v", a.Current)
	_, hasID := a.Current["event_id"]
	testdb.Require(t, !hasID, "current should only hold whitelisted fields: %v", a.Current)

	// 作廢草稿後資料仍不變。
	testdb.Require(t, f.ev.Discard(ctx, f.uid, am.ID) == nil, "discard")
	amt, _ = f.expenseAmount(line)
	testdb.Require(t, amt.Equal(decimal.RequireFromString("350")), "expense changed after discard: %s", amt)
}

func TestAmend_RejectsFieldOutsideWhitelist(t *testing.T) {
	f := setup(t)
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")
	_, err := f.amendDraft("2026-11-15", one("expense_line", line, "update", fmt.Sprintf(`{"event_id":"%s"}`, uuid.New())))
	wantApp(t, err, "invalid", "amendments[0].set.event_id")
	_, err = f.amendDraft("2026-11-15", one("expense_line", line, "update", `{"merchant":"x","position":3}`))
	wantApp(t, err, "invalid", "amendments[0].set.position")
}

func TestAmend_ValidatesValuesWithLineRules(t *testing.T) {
	f := setup(t)
	usd := f.account("美元帳戶", "USD", accounts.TypeCash)
	twd := f.account("台幣帳戶", "TWD", accounts.TypeCash)
	card := f.account("信用卡", "TWD", accounts.TypeCreditCard)
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{
		"expenses":[{"amount":"350","category_id":"%s"}],
		"incomes":[{"amount":"100","category_id":"%s"}],
		"budget_entries":[{"budget_id":"%s","amount":"500","kind":"allocation"}],
		"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"10","amount_to":"320","fx_rate":"32"}],
		"balances":[{"account_id":"%s","amount":"1000"}]}`, f.food, f.pay, f.fund, usd, twd, card))
	expense := f.lineID("expense_lines", exp.ID, "")
	income := f.lineID("income_lines", exp.ID, "")
	budget := f.lineID("budget_entries", exp.ID, "")
	transfer := f.lineID("transfers", exp.ID, "")
	balance := f.lineID("balance_snapshots", exp.ID, "")

	cases := []struct {
		target string
		id     uuid.UUID
		set    string
		field  string
	}{
		{"expense_line", expense, `{"amount":"0"}`, "amendments[0].set.amount"},
		{"expense_line", expense, `{"amount":"1.234"}`, "amendments[0].set.amount"},
		{"expense_line", expense, fmt.Sprintf(`{"category_id":"%s"}`, f.pay), "amendments[0].set.category_id"},
		{"expense_line", expense, fmt.Sprintf(`{"tag_ids":["%s","%s"]}`, f.tag, f.tag), "amendments[0].set.tag_ids[1]"},
		{"expense_line", expense, fmt.Sprintf(`{"budget_override_id":"%s"}`, f.food), "amendments[0].set.budget_override_id"},
		{"expense_line", expense, `{"amount":null}`, "amendments[0].set.amount"},
		{"expense_line", expense, `{"amount":"abc"}`, "amendments[0].set.amount"},
		{"income_line", income, `{"amount":"-5"}`, "amendments[0].set.amount"},
		{"income_line", income, fmt.Sprintf(`{"account_id":"%s"}`, uuid.New()), "amendments[0].set.account_id"},
		{"budget_entry", budget, `{"amount":"-500"}`, "amendments[0].set.amount"},
		{"budget_entry", budget, fmt.Sprintf(`{"budget_id":"%s"}`, f.food), "amendments[0].set.budget_id"},
		{"transfer", transfer, `{"fx_rate":null}`, "amendments[0].set.fx_rate"},
		{"transfer", transfer, `{"amount_to":"0"}`, "amendments[0].set.amount_to"},
		{"balance_snapshot", balance, `{"amount":"-1"}`, "amendments[0].set.amount"},
		{"balance_snapshot", balance, `{"account_id":"%s"}`, "amendments[0].set.account_id"},
		{"expense_line", expense, `{}`, "amendments[0].set"},
	}
	for _, c := range cases {
		_, err := f.amendDraft("2026-11-15", one(c.target, c.id, "update", c.set))
		wantApp(t, err, "invalid", c.field)
	}

	// 只檢查有修改的欄位：分類封存後仍可修改金額。
	_, err := f.cat.Archive(context.Background(), f.uid, f.food)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = f.amendDraft("2026-11-15", one("expense_line", expense, "update", `{"amount":"360"}`))
	testdb.Require(t, err == nil, "amount change on archived category: %v", err)

	// 結構規則
	_, err = f.amendDraft("2026-11-15", one("expense_line", expense, "void", `{"amount":"1"}`))
	wantApp(t, err, "invalid", "amendments[0].set")
	_, err = f.amendDraft("2026-11-15", one("expense_line", expense, "delete", ""))
	wantApp(t, err, "invalid", "amendments[0].action")
	_, err = f.amendDraft("2026-11-15", one("category", expense, "void", ""))
	wantApp(t, err, "invalid", "amendments[0].target")
	_, err = f.amendDraft("2026-11-15", one("income_line", expense, "void", ""))
	wantApp(t, err, "invalid", "amendments[0].target_id")

	// amendment 事件只能有 amendments；其他事件不能有 amendments。
	_, err = f.ev.CreateDraft(context.Background(), f.uid, events.CreateInput{
		Kind: "amendment", OccurredOn: "2026-11-15",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(fmt.Sprintf(
			`{"amendments":%s,"incomes":[{"amount":"5","category_id":"%s"}]}`, one("income_line", income, "void", ""), f.pay))},
	})
	wantApp(t, err, "invalid", "incomes")
	_, err = f.ev.CreateDraft(context.Background(), f.uid, events.CreateInput{
		Kind: "general", OccurredOn: "2026-11-15",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(`{"amendments":` + one("income_line", income, "void", "") + `}`)},
	})
	wantApp(t, err, "invalid", "amendments")

	// 沒有任何修改項目的提案不能確認。
	empty := f.mustAmendDraft("2026-11-15", `[]`)
	_, err = f.ev.Confirm(context.Background(), f.uid, empty.ID)
	wantApp(t, err, "invalid", "amendments")
}

func TestAmend_RejectsTargetInDraftEvent(t *testing.T) {
	f := setup(t)
	draft := f.draftOn("general", "2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", draft.ID, "")
	_, err := f.amendDraft("2026-11-15", one("expense_line", line, "update", `{"amount":"380"}`))
	wantApp(t, err, "invalid", "amendments[0].target_id")

	_, err = f.amendDraft("2026-11-15", one("expense_line", uuid.New(), "void", ""))
	wantApp(t, err, "invalid", "amendments[0].target_id")

	// 他人的紀錄視為不存在。
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	mine := f.lineID("expense_lines", exp.ID, "")
	other := testdb.NewUser(t, f.ev.Pool)
	_, err = f.ev.CreateDraft(context.Background(), other, events.CreateInput{
		Kind: "amendment", OccurredOn: "2026-11-15",
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(`{"amendments":` + one("expense_line", mine, "void", "") + `}`)},
	})
	wantApp(t, err, "invalid", "amendments[0].target_id")
}

func TestAmend_RejectsAutoDeductionTarget(t *testing.T) {
	f := setup(t)
	f.rule(f.food, f.fund, "2026-01-01")
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	ded := f.lineID("budget_entries", exp.ID, "AND kind='auto_deduction'")
	_, err := f.amendDraft("2026-11-15", one("budget_entry", ded, "update", `{"amount":"-1"}`))
	wantApp(t, err, "invalid", "amendments[0].target_id")
	_, err = f.amendDraft("2026-11-15", one("budget_entry", ded, "void", ""))
	wantApp(t, err, "invalid", "amendments[0].target_id")
}

func TestAmend_CategoryChangeUsesRuleAtOriginalDate(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	meal := f.category(categories.KindExpense, "伙食")
	living := f.category(categories.KindBudget, "生活伙食")
	fun := f.category(categories.KindBudget, "娛樂學習")
	f.rule(meal, living, "2026-01-01")
	f.rule(meal, fun, "2026-10-01")
	exp := f.confirmed("2026-09-30", fmt.Sprintf(`{"expenses":[{"amount":"180","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")
	testdb.Require(t, len(f.liveDeductions(line)) == 0, "unexpected deduction before amendment")

	am := f.mustAmendDraft("2026-11-15", one("expense_line", line, "update", fmt.Sprintf(`{"category_id":"%s"}`, meal)))
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	d := wantOneDeduction(t, f.liveDeductions(line), living, "-180")
	testdb.Require(t, d.eventID == exp.ID, "deduction event %s", d.eventID)

	// 改成 override 後改用 override 的預算，且舊扣款被作廢。
	am2 := f.mustAmendDraft("2026-11-16", one("expense_line", line, "update", fmt.Sprintf(`{"budget_override_id":"%s"}`, fun)))
	_, err = f.ev.Confirm(ctx, f.uid, am2.ID)
	testdb.Require(t, err == nil, "confirm override: %v", err)
	d = wantOneDeduction(t, f.liveDeductions(line), fun, "-180")
	testdb.Require(t, d.ruleID == nil, "override deduction has rule %v", d.ruleID)
}

func TestAmend_TagsAndOtherTargets(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	usd := f.account("美元帳戶", "USD", accounts.TypeCash)
	twd := f.account("台幣帳戶", "TWD", accounts.TypeCash)
	trip := f.category(categories.KindTag, "出差")
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{
		"expenses":[{"amount":"350","category_id":"%s","tag_ids":["%s"]}],
		"incomes":[{"amount":"100","category_id":"%s"}],
		"budget_entries":[{"budget_id":"%s","amount":"500","kind":"allocation"}],
		"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"10","amount_to":"320","fx_rate":"32"}],
		"balances":[{"account_id":"%s","amount":"1000"}]}`, f.food, f.tag, f.pay, f.fund, usd, twd, twd))
	expense := f.lineID("expense_lines", exp.ID, "")

	amendments := fmt.Sprintf(`[
		{"target":"expense_line","target_id":"%s","action":"update","set":{"tag_ids":["%s"],"note":"改標籤"}},
		{"target":"income_line","target_id":"%s","action":"update","set":{"amount":"120","account_id":"%s"}},
		{"target":"budget_entry","target_id":"%s","action":"update","set":{"amount":"600"}},
		{"target":"transfer","target_id":"%s","action":"update","set":{"amount_to":"325","fx_rate":"32.5"}},
		{"target":"balance_snapshot","target_id":"%s","action":"void"}]`,
		expense, trip,
		f.lineID("income_lines", exp.ID, ""), twd,
		f.lineID("budget_entries", exp.ID, ""),
		f.lineID("transfers", exp.ID, ""),
		f.lineID("balance_snapshots", exp.ID, ""))
	am := f.mustAmendDraft("2026-11-15", amendments)
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)

	got, err := f.ev.Get(ctx, f.uid, exp.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	l := readLines(t, got)
	testdb.Require(t, len(l.Expenses) == 1 && len(l.Expenses[0].TagIDs) == 1 && l.Expenses[0].TagIDs[0] == trip && l.Expenses[0].Note == "改標籤", "expense %+v", l.Expenses)
	testdb.Require(t, l.Incomes[0].Amount.Equal(decimal.NewFromInt(120)) && l.Incomes[0].AccountID != nil && *l.Incomes[0].AccountID == twd, "income %+v", l.Incomes)
	testdb.Require(t, l.BudgetEntries[0].Amount.Equal(decimal.NewFromInt(600)), "budget %+v", l.BudgetEntries)
	testdb.Require(t, l.Transfers[0].AmountTo.Equal(decimal.NewFromInt(325)) && l.Transfers[0].FxRate.Equal(decimal.RequireFromString("32.5")), "transfer %+v", l.Transfers)
	testdb.Require(t, len(l.Balances) == 0, "balance not voided %+v", l.Balances)

	cs := f.changes(am.ID)
	testdb.Require(t, len(cs) == 5, "want 5 record_changes, got %d", len(cs))
	tables := map[string]change{}
	for _, c := range cs {
		tables[c.table] = c
	}
	ec := tables["finance.expense_lines"]
	testdb.Require(t, fmt.Sprint(ec.before["tag_ids"]) == fmt.Sprintf("[%s]", f.tag) && fmt.Sprint(ec.after["tag_ids"]) == fmt.Sprintf("[%s]", trip), "tags %v → %v", ec.before["tag_ids"], ec.after["tag_ids"])
	testdb.Require(t, tables["finance.transfers"].before["fx_rate"] == "32" && tables["finance.transfers"].after["fx_rate"] == "32.5", "fx %+v", tables["finance.transfers"])

	// 改回原本的標籤（曾被作廢的標籤列重新啟用）。
	back := f.mustAmendDraft("2026-11-16", one("expense_line", expense, "update", fmt.Sprintf(`{"tag_ids":["%s","%s"]}`, f.tag, trip)))
	_, err = f.ev.Confirm(ctx, f.uid, back.ID)
	testdb.Require(t, err == nil, "confirm tags back: %v", err)
	got, _ = f.ev.Get(ctx, f.uid, exp.ID)
	tags := readLines(t, got).Expenses[0].TagIDs
	testdb.Require(t, len(tags) == 2 && tags[0] == f.tag && tags[1] == trip, "tags %v", tags)
}

func TestAmend_TargetVoidedByOtherAmendmentIsConflict(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")
	voidIt := f.mustAmendDraft("2026-11-15", one("expense_line", line, "void", ""))
	update := f.mustAmendDraft("2026-11-15", one("expense_line", line, "update", `{"amount":"380"}`))

	_, err := f.ev.Confirm(ctx, f.uid, voidIt.ID)
	testdb.Require(t, err == nil, "confirm void: %v", err)
	_, err = f.ev.Confirm(ctx, f.uid, update.ID)
	wantApp(t, err, "conflict", "")
	got, _ := f.ev.Get(ctx, f.uid, update.ID)
	testdb.Require(t, got.Status == "draft", "status %s", got.Status)
	testdb.Require(t, len(f.changes(update.ID)) == 0, "changes recorded for failed amendment")

	// 同一個提案中先作廢再修改同一筆，也是 conflict。
	exp2 := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"}]}`, f.food))
	line2 := f.lineID("expense_lines", exp2.ID, "")
	both := f.mustAmendDraft("2026-11-15", fmt.Sprintf(`[{"target":"expense_line","target_id":"%s","action":"void"},
		{"target":"expense_line","target_id":"%s","action":"update","set":{"amount":"20"}}]`, line2, line2))
	_, err = f.ev.Confirm(ctx, f.uid, both.ID)
	wantApp(t, err, "conflict", "")
	_, voided := f.expenseAmount(line2)
	testdb.Require(t, !voided, "partial amendment applied")
}

func TestAmend_ConcurrentConfirmsOnSameTarget(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.rule(f.food, f.fund, "2026-01-01")
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")
	ids := []uuid.UUID{
		f.mustAmendDraft("2026-11-15", one("expense_line", line, "void", "")).ID,
		f.mustAmendDraft("2026-11-15", one("expense_line", line, "void", "")).ID,
	}

	// 另一個交易先鎖住目標列，等兩個確認都卡在鎖上之後才放開，讓兩者確實重疊。
	blocker, err := f.ev.Pool.Begin(ctx)
	testdb.Require(t, err == nil, "begin blocker: %v", err)
	defer func() { _ = blocker.Rollback(ctx) }()
	_, err = blocker.Exec(ctx, `SELECT set_config('app.user_id', $1, true)`, f.uid.String())
	testdb.Require(t, err == nil, "set user: %v", err)
	_, err = blocker.Exec(ctx, `SELECT 1 FROM finance.expense_lines WHERE id=$1 FOR UPDATE`, line)
	testdb.Require(t, err == nil, "lock target: %v", err)

	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id uuid.UUID) {
			defer wg.Done()
			_, errs[i] = f.ev.Confirm(ctx, f.uid, id)
		}(i, id)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		// pg_stat_activity 在同一交易內是固定快照，所以用另一條連線查詢。
		err := f.ev.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting)
		testdb.Require(t, err == nil, "count waiters: %v", err)
		if waiting >= 2 {
			break
		}
		testdb.Require(t, time.Now().Before(deadline), "confirms never blocked on the target row (waiting=%d)", waiting)
		time.Sleep(20 * time.Millisecond)
	}
	testdb.Require(t, blocker.Commit(ctx) == nil, "release blocker")
	wg.Wait()

	var ok, conflicts int
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		ae, isApp := err.(*apperr.Error)
		testdb.Require(t, isApp && ae.Code == "conflict", "unexpected error %v", err)
		conflicts++
	}
	testdb.Require(t, ok == 1 && conflicts == 1, "ok=%d conflicts=%d errs=%v", ok, conflicts, errs)
	testdb.Require(t, len(f.changes(ids[0]))+len(f.changes(ids[1])) == 1, "want exactly one record_change")
}

func TestAmend_KeepsSalaryAndMoveTotalsBalanced(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	invest := f.category(categories.KindBudget, "投資儲蓄")
	fun := f.category(categories.KindBudget, "娛樂學習")
	moves := f.confirmed("2026-09-01", fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"-5000","kind":"move"},{"budget_id":"%s","amount":"5000","kind":"move"}]}`, invest, fun))
	legs := readLines(t, moves).BudgetEntries
	testdb.Require(t, len(legs) == 2 && legs[0].ID != nil && legs[1].ID != nil, "legs %+v", legs)

	// 只作廢移轉的一邊 → 合計不為 0。
	am := f.mustAmendDraft("2026-11-15", one("budget_entry", *legs[1].ID, "void", ""))
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	wantApp(t, err, "invalid", "amendments")
	testdb.Require(t, contains(err, "5,000"), "message %v", err)
	// 只改一邊的金額 → 合計不為 0。
	am = f.mustAmendDraft("2026-11-15", one("budget_entry", *legs[1].ID, "update", `{"amount":"4000"}`))
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	wantApp(t, err, "invalid", "amendments")
	// 兩邊一起改 → 通過。
	am = f.mustAmendDraft("2026-11-15", fmt.Sprintf(`[
		{"target":"budget_entry","target_id":"%s","action":"update","set":{"amount":"-4000"}},
		{"target":"budget_entry","target_id":"%s","action":"update","set":{"amount":"4000"}}]`, *legs[0].ID, *legs[1].ID))
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "paired move change: %v", err)
	// 兩邊一起作廢 → 通過。
	am = f.mustAmendDraft("2026-11-15", fmt.Sprintf(`[
		{"target":"budget_entry","target_id":"%s","action":"void"},
		{"target":"budget_entry","target_id":"%s","action":"void"}]`, *legs[0].ID, *legs[1].ID))
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "paired move void: %v", err)

	salary := f.draftOn("salary", "2026-11-05", salaryLines(f, "1000", "1000"))
	salary, err = f.ev.Confirm(ctx, f.uid, salary.ID)
	testdb.Require(t, err == nil, "confirm salary: %v", err)
	sl := readLines(t, salary)
	income, alloc := *sl.Incomes[0].ID, *sl.BudgetEntries[0].ID

	// 只改收入 → 分配合計不等於收入。
	am = f.mustAmendDraft("2026-11-15", one("income_line", income, "update", `{"amount":"1200"}`))
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	wantApp(t, err, "invalid", "amendments")
	testdb.Require(t, contains(err, "1,200"), "message %v", err)
	// 只作廢分配 → 失敗。
	am = f.mustAmendDraft("2026-11-15", one("budget_entry", alloc, "void", ""))
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	wantApp(t, err, "invalid", "amendments")
	got, _ := f.ev.Get(ctx, f.uid, salary.ID)
	testdb.Require(t, readLines(t, got).Incomes[0].Amount.Equal(decimal.NewFromInt(1000)) && len(readLines(t, got).BudgetEntries) == 1, "data changed by failed amendment: %s", got.Payload["finance"])
	// 收入與分配一起改 → 通過。
	am = f.mustAmendDraft("2026-11-15", fmt.Sprintf(`[
		{"target":"income_line","target_id":"%s","action":"update","set":{"amount":"1200"}},
		{"target":"budget_entry","target_id":"%s","action":"update","set":{"amount":"1200"}}]`, income, alloc))
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "paired salary change: %v", err)
}

func contains(err error, s string) bool {
	ae, ok := err.(*apperr.Error)
	return ok && strings.Contains(ae.Message, s)
}

// 只改金額時沿用原扣款的預算與規則；之後新增的規則（即使生效日在過去）不影響已入帳的扣款。
func TestAmend_AmountOnlyKeepsOriginalDeductionBudget(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.rule(f.food, f.fund, "2026-01-01")
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")
	orig := wantOneDeduction(t, f.liveDeductions(line), f.fund, "-350")
	testdb.Require(t, orig.ruleID != nil, "original deduction has no rule")

	other := f.category(categories.KindBudget, "娛樂學習")
	f.rule(f.food, other, "2026-08-01")

	am := f.mustAmendDraft("2026-11-15", one("expense_line", line, "update", `{"amount":"380"}`))
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm amendment: %v", err)
	d := wantOneDeduction(t, f.liveDeductions(line), f.fund, "-380")
	testdb.Require(t, d.ruleID != nil && *d.ruleID == *orig.ruleID, "rule %v, want %v", d.ruleID, *orig.ruleID)
	testdb.Require(t, len(f.deductions(exp.ID)) == 2, "want old (voided) + new deduction, got %d", len(f.deductions(exp.ID)))
}

// 已確認的修改提案讀回時不附 current（此時目標已是修改後的值，容易誤認為修改前）。
func TestAmend_ConfirmedAmendmentOmitsCurrent(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")
	am := f.mustAmendDraft("2026-11-15", one("expense_line", line, "update", `{"amount":"380"}`))
	testdb.Require(t, readLines(t, am).Amendments[0].Current != nil, "draft should include current")
	conf, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	// Confirm 本身的回應也不附 current。
	testdb.Require(t, !strings.Contains(string(conf.Payload["finance"]), `"current"`), "confirm payload %s", conf.Payload["finance"])
	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	l := readLines(t, got)
	testdb.Require(t, len(l.Amendments) == 1 && l.Amendments[0].Current == nil, "current on confirmed: %v", l.Amendments[0].Current)
	testdb.Require(t, !strings.Contains(string(got.Payload["finance"]), `"current"`), "payload %s", got.Payload["finance"])
}

func TestAmend_IncomeAccountCurrencyMismatch(t *testing.T) {
	f := setup(t)
	twd := f.account("台幣帳戶", "TWD", accounts.TypeCash)
	usd := f.account("美元帳戶", "USD", accounts.TypeCash)
	inc := f.confirmed("2026-09-01", fmt.Sprintf(`{"incomes":[{"amount":"1000","category_id":"%s","account_id":"%s"}]}`, f.pay, twd))
	line := f.lineID("income_lines", inc.ID, "")
	_, err := f.amendDraft("2026-11-15", one("income_line", line, "update", fmt.Sprintf(`{"account_id":"%s"}`, usd)))
	wantApp(t, err, "invalid", "amendments[0].set.account_id")

	// 帳戶與幣別一起改則可以。
	am := f.mustAmendDraft("2026-11-15", one("income_line", line, "update", fmt.Sprintf(`{"account_id":"%s","currency":"USD"}`, usd)))
	_, err = f.ev.Confirm(context.Background(), f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	got, err := f.ev.Get(context.Background(), f.uid, inc.ID)
	testdb.Require(t, err == nil && readLines(t, got).Incomes[0].Currency == "USD", "after amend: %v %+v", err, got.Payload)
}

func TestAmend_ExpenseCurrency(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	usd := f.budgetIn("美元旅遊", "USD")
	f.rule(f.food, f.fund, "2026-01-01")
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"50","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")

	// 扣款預算為台幣，只改幣別為美元不行。
	_, err := f.amendDraft("2026-11-15", one("expense_line", line, "update", `{"currency":"USD"}`))
	wantApp(t, err, "invalid", "amendments[0].set.currency")

	// 同時指定美元預算則可以，扣款改到美元預算。
	am := f.mustAmendDraft("2026-11-15", one("expense_line", line, "update", fmt.Sprintf(`{"currency":"USD","budget_override_id":"%s"}`, usd)))
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	wantOneDeduction(t, f.liveDeductions(line), usd, "-50")
	got, err := f.ev.Get(ctx, f.uid, exp.ID)
	testdb.Require(t, err == nil && readLines(t, got).Expenses[0].Currency == "USD", "after amend: %v %+v", err, got.Payload)
	cs := f.changes(am.ID)
	testdb.Require(t, len(cs) == 1 && cs[0].before["currency"] == "TWD" && cs[0].after["currency"] == "USD", "changes %+v", cs)

	// 沒有對應預算的支出可以直接改幣別。
	misc := f.category(categories.KindExpense, "雜項")
	exp2 := f.confirmed("2026-09-02", fmt.Sprintf(`{"expenses":[{"amount":"20","category_id":"%s"}]}`, misc))
	line2 := f.lineID("expense_lines", exp2.ID, "")
	am2 := f.mustAmendDraft("2026-11-15", one("expense_line", line2, "update", `{"currency":"USD"}`))
	_, err = f.ev.Confirm(ctx, f.uid, am2.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
}

// 配息收入是台幣證券帳戶的流出，必須以台幣記錄。
func TestWriteDraft_DividendMustBeTWD(t *testing.T) {
	f := setup(t)
	broker := f.account("券商", "TWD", accounts.TypeBrokerage)
	_, err := f.draft(fmt.Sprintf(`{"incomes":[{"amount":"100","category_id":"%s","currency":"USD","basket_account_id":"%s"}]}`, f.pay, broker))
	wantApp(t, err, "invalid", "incomes[0].currency")
}

func TestAmend_DividendCurrencyMustBeTWD(t *testing.T) {
	f := setup(t)
	broker := f.account("券商", "TWD", accounts.TypeBrokerage)
	inc := f.confirmed("2026-09-01", fmt.Sprintf(`{"incomes":[{"amount":"600","category_id":"%s","basket_account_id":"%s"}]}`, f.pay, broker))
	line := f.lineID("income_lines", inc.ID, "")
	_, err := f.amendDraft("2026-11-15", one("income_line", line, "update", `{"currency":"USD"}`))
	wantApp(t, err, "invalid", "amendments[0].set.currency")
}

func TestAmend_VoidOneSideOfFxMove(t *testing.T) {
	f := setup(t)
	twd := f.category(categories.KindBudget, "台幣預算")
	usd := f.budgetIn("美元預算", "USD")
	mv := f.confirmed("2026-09-01", fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"-32000","kind":"move"},{"budget_id":"%s","amount":"1000","kind":"move"}]}`, twd, usd))
	legs := readLines(t, mv).BudgetEntries
	testdb.Require(t, len(legs) == 2 && legs[0].ID != nil && legs[1].ID != nil, "legs %+v", legs)
	var usdLeg uuid.UUID
	for _, l := range legs {
		if l.BudgetID == usd {
			usdLeg = *l.ID
		}
	}
	am := f.mustAmendDraft("2026-11-15", one("budget_entry", usdLeg, "void", ""))
	_, err := f.ev.Confirm(context.Background(), f.uid, am.ID)
	wantApp(t, err, "invalid", "amendments")
	testdb.Require(t, contains(err, "32,000"), "message %v", err)
}

// 預算異動的 budget_id 只能改到同幣別的預算。
func TestAmend_BudgetEntryCannotChangeCurrency(t *testing.T) {
	f := setup(t)
	twd := f.category(categories.KindBudget, "台幣預算")
	twd2 := f.category(categories.KindBudget, "台幣預算二")
	usd := f.budgetIn("美元預算", "USD")
	ev := f.confirmed("2026-09-01", fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"1000","kind":"allocation"}]}`, twd))
	entry := *readLines(t, ev).BudgetEntries[0].ID

	_, err := f.amendDraft("2026-11-15", one("budget_entry", entry, "update", fmt.Sprintf(`{"budget_id":"%s"}`, usd)))
	wantApp(t, err, "invalid", "amendments[0].set.budget_id")
	testdb.Require(t, contains(err, "不能把預算異動改到不同幣別的預算，請作廢後重新記錄"), "message %v", err)

	f.mustAmendDraft("2026-11-15", one("budget_entry", entry, "update", fmt.Sprintf(`{"budget_id":"%s"}`, twd2)))
	f.mustAmendDraft("2026-11-15", one("budget_entry", entry, "update", `{"amount":"900"}`))
}

// 草稿期修改提案的轉移 current 附上轉出、轉入帳戶，讓卡片依帳戶幣別顯示金額；修改紀錄不含帳戶。
func TestAmend_TransferCurrentIncludesAccounts(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	twd := f.account("台幣帳戶", "TWD", accounts.TypeCash)
	usd := f.account("美元帳戶", "USD", accounts.TypeCash)
	ev := f.confirmed("2026-09-01", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"32000","amount_to":"1000","fx_rate":"32"}]}`, twd, usd))
	am := f.mustAmendDraft("2026-11-15", one("transfer", f.lineID("transfers", ev.ID, ""), "update", `{"note":"x"}`))

	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	cur := readLines(t, got).Amendments[0].Current
	testdb.Require(t, cur["from_account_id"] == twd.String() && cur["to_account_id"] == usd.String(), "current %+v", cur)

	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	cs := f.changes(am.ID)
	_, has := cs[0].before["from_account_id"]
	testdb.Require(t, len(cs) == 1 && !has, "changes %+v", cs)
}

// 草稿期修改提案的餘額、交易、預算異動 current 附上顯示用欄位（帳戶、代號、類型）；修改紀錄不含這些欄位。
func TestAmend_CurrentIncludesDisplayFields(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	usd := f.account("美元帳戶", "USD", accounts.TypeCash)
	broker := f.account("永豐", "TWD", accounts.TypeBrokerage)
	budget := f.category(categories.KindBudget, "台幣預算")
	f.instrument("2330", "TW", "equity", "台積電")
	ev := f.confirmed("2026-09-01", fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"500","kind":"allocation"}],"balances":[{"account_id":"%s","amount":"1000"}]}`, budget, usd))
	tr := f.confirmed("2026-09-02", trades(trade(broker, "2330", "10")))
	am := f.mustAmendDraft("2026-11-15", fmt.Sprintf(`[
		{"target":"balance_snapshot","target_id":"%s","action":"update","set":{"amount":"900"}},
		{"target":"investment_trade","target_id":"%s","action":"update","set":{"price":"110"}},
		{"target":"budget_entry","target_id":"%s","action":"update","set":{"amount":"600"}}]`,
		f.lineID("balance_snapshots", ev.ID, ""), f.lineID("investment_trades", tr.ID, ""), f.lineID("budget_entries", ev.ID, "")))

	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	as := readLines(t, got).Amendments
	testdb.Require(t, as[0].Current["account_id"] == usd.String(), "balance current %+v", as[0].Current)
	testdb.Require(t, as[1].Current["account_id"] == broker.String() && as[1].Current["symbol"] == "2330", "trade current %+v", as[1].Current)
	testdb.Require(t, as[2].Current["kind"] == "allocation", "budget current %+v", as[2].Current)

	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	// 確認後讀回的 before 也附上同樣的顯示欄位。
	got, err = f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get confirmed: %v", err)
	bs := readLines(t, got).Amendments
	testdb.Require(t, bs[0].Before["account_id"] == usd.String(), "balance before %+v", bs[0].Before)
	testdb.Require(t, bs[1].Before["account_id"] == broker.String() && bs[1].Before["symbol"] == "2330", "trade before %+v", bs[1].Before)
	testdb.Require(t, bs[2].Before["kind"] == "allocation", "budget before %+v", bs[2].Before)
	for _, c := range f.changes(am.ID) {
		for _, k := range []string{"account_id", "symbol", "kind"} {
			_, has := c.before[k]
			testdb.Require(t, !has, "before should not include %s: %+v", k, c.before)
		}
	}
}

// 已確認的修改提案讀回時附 before（修改紀錄中的修改前內容），讓卡片顯示修改前的值與幣別。
func TestAmend_ConfirmedReadsBefore(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s"}]}`, f.food))
	am := f.mustAmendDraft("2026-11-15", one("expense_line", f.lineID("expense_lines", exp.ID, ""), "update", `{"amount":"150"}`))
	testdb.Require(t, readLines(t, am).Amendments[0].Before == nil, "draft should not include before")
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	a := readLines(t, got).Amendments[0]
	testdb.Require(t, a.Current == nil, "current %v", a.Current)
	testdb.Require(t, a.Before["amount"] == "100" && a.Before["currency"] == "TWD", "before %v", a.Before)
}

func TestAmend_ConfirmedTransferBefore(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	twd := f.account("台幣帳戶", "TWD", accounts.TypeCash)
	usd := f.account("美元帳戶", "USD", accounts.TypeCash)
	ev := f.confirmed("2026-09-01", fmt.Sprintf(`{"transfers":[{"from_account_id":"%s","to_account_id":"%s","amount_from":"32000","amount_to":"1000","fx_rate":"32"}]}`, twd, usd))
	am := f.mustAmendDraft("2026-11-15", one("transfer", f.lineID("transfers", ev.ID, ""), "update", `{"amount_from":"33000","fx_rate":"33"}`))
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	b := readLines(t, got).Amendments[0].Before
	testdb.Require(t, b["amount_from"] == "32000" && b["from_account_id"] == twd.String() && b["to_account_id"] == usd.String(), "before %v", b)
}

func TestAmend_ConfirmedVoidBefore(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.confirmed("2026-09-01", fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s","merchant":"全聯"}]}`, f.food))
	am := f.mustAmendDraft("2026-11-15", one("expense_line", f.lineID("expense_lines", exp.ID, ""), "void", ""))
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	b := readLines(t, got).Amendments[0].Before
	testdb.Require(t, b["amount"] == "100" && b["merchant"] == "全聯" && b["category_id"] == f.food.String(), "before %v", b)
}

func TestAmend_CashBalanceNegativeRejected(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	ev := f.confirmed("2026-09-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1000"}]}`, cash))
	_, err := f.amendDraft("2026-11-15", one("balance_snapshot", f.lineID("balance_snapshots", ev.ID, ""), "update", `{"amount":"-5"}`))
	wantApp(t, err, "invalid", "amendments[0].set.amount")
}

func TestAmend_DeductionAmountValidated(t *testing.T) {
	f := setup(t)
	cash := f.account("現金", "TWD", accounts.TypeCash)
	ev := f.confirmed("2026-09-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"52300"}]}`, cash))
	id := f.lineID("balance_snapshots", ev.ID, "")
	// 直接把已確認快照改成扣款快照（確認時的計算不在這裡測）。
	_, err := testdb.Superuser(t, f.ev.Pool).Exec(context.Background(),
		`UPDATE finance.balance_snapshots SET delta=-3300, balance_on='2026-09-01', prev_amount=52300, amount=49000 WHERE id=$1`, id)
	testdb.Require(t, err == nil, "make deduction: %v", err)
	for _, v := range []string{`"-5"`, `"1.23456"`} {
		_, err = f.amendDraft("2026-11-15", one("balance_snapshot", id, "update", `{"amount":`+v+`}`))
		wantApp(t, err, "invalid", "amendments[0].set.amount")
	}
	_, err = f.amendDraft("2026-11-15", one("balance_snapshot", id, "update", `{"amount":"49000"}`))
	testdb.Require(t, err == nil, "valid amount: %v", err)
}

// 草稿修改提案的 current 附上原明細所屬事件的日期，供畫面顯示。
func TestReadAmendments_CurrentHasOccurredOn(t *testing.T) {
	f := setup(t)
	exp := f.confirmed("2026-12-02", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	am := f.mustAmendDraft("2026-12-08", one("expense_line", f.lineID("expense_lines", exp.ID, ""), "update", `{"amount":"380"}`))
	c := readLines(t, am).Amendments[0].Current
	testdb.Require(t, c["occurred_on"] == "2026-12-02", "current %v", c)
}

// 已確認修改提案的 before 附上原明細所屬事件的日期。
func TestReadAmendments_BeforeHasOccurredOn(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.confirmed("2026-12-02", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	am := f.mustAmendDraft("2026-12-08", one("expense_line", f.lineID("expense_lines", exp.ID, ""), "update", `{"amount":"380"}`))
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	b := readLines(t, got).Amendments[0].Before
	testdb.Require(t, b["occurred_on"] == "2026-12-02", "before %v", b)
}

// 輸入時帶的 current.occurred_on 一律忽略，不會進修改紀錄。
func TestAmendment_InputOccurredOnIgnored(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.confirmed("2026-12-02", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")
	am := f.mustAmendDraft("2026-12-08", one("expense_line", line, "update", `{"amount":"380"}`))
	items := fmt.Sprintf(`[{"target":"expense_line","target_id":"%s","action":"update","set":{"amount":"380"},"current":{"occurred_on":"1999-01-01"},"before":{"occurred_on":"1999-01-01"}}]`, line)
	_, err := f.ev.ReplaceDraft(ctx, f.uid, am.ID, events.CreateInput{
		Kind: "amendment", OccurredOn: "2026-12-08", Note: "修正金額", Source: events.Source{Type: "chat", Ref: "conv-1"},
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(`{"amendments":` + items + `}`)},
	})
	testdb.Require(t, err == nil, "replace: %v", err)
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	for _, c := range f.changes(am.ID) {
		_, hasBefore := c.before["occurred_on"]
		_, hasAfter := c.after["occurred_on"]
		testdb.Require(t, !hasBefore && !hasAfter, "record change %v / %v", c.before, c.after)
	}
}

// 餘額快照的 current 與 before 同樣附上原明細所屬事件的日期。
func TestReadAmendments_BalanceSnapshotOccurredOn(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cash := f.account("現金", "TWD", accounts.TypeCash)
	ev := f.confirmed("2026-09-01", fmt.Sprintf(`{"balances":[{"account_id":"%s","amount":"1000"}]}`, cash))
	am := f.mustAmendDraft("2026-12-08", one("balance_snapshot", f.lineID("balance_snapshots", ev.ID, ""), "update", `{"amount":"1200"}`))
	c := readLines(t, am).Amendments[0].Current
	testdb.Require(t, c["occurred_on"] == "2026-09-01", "current %v", c)
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	b := readLines(t, got).Amendments[0].Before
	testdb.Require(t, b["occurred_on"] == "2026-09-01", "before %v", b)
}

// 找不到目標時不附 occurred_on：草稿的 current 整個不附，已確認的 before 只有修改紀錄的內容。
func TestReadAmendments_OccurredOnOmittedWhenTargetMissing(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	su := testdb.Superuser(t, f.ev.Pool)

	exp := f.confirmed("2026-12-02", fmt.Sprintf(`{"expenses":[{"amount":"350","category_id":"%s"}]}`, f.food))
	line := f.lineID("expense_lines", exp.ID, "")
	am := f.mustAmendDraft("2026-12-08", one("expense_line", line, "update", `{"amount":"380"}`))
	_, err := su.Exec(ctx, `DELETE FROM finance.expense_lines WHERE id=$1`, line)
	testdb.Require(t, err == nil, "delete: %v", err)
	got, err := f.ev.Get(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	testdb.Require(t, readLines(t, got).Amendments[0].Current == nil, "current %v", readLines(t, got).Amendments[0].Current)

	exp2 := f.confirmed("2026-12-03", fmt.Sprintf(`{"expenses":[{"amount":"100","category_id":"%s"}]}`, f.food))
	line2 := f.lineID("expense_lines", exp2.ID, "")
	am2 := f.mustAmendDraft("2026-12-08", one("expense_line", line2, "update", `{"amount":"150"}`))
	_, err = f.ev.Confirm(ctx, f.uid, am2.ID)
	testdb.Require(t, err == nil, "confirm: %v", err)
	_, err = su.Exec(ctx, `DELETE FROM finance.expense_lines WHERE id=$1`, line2)
	testdb.Require(t, err == nil, "delete: %v", err)
	got2, err := f.ev.Get(ctx, f.uid, am2.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	b := readLines(t, got2).Amendments[0].Before
	_, has := b["occurred_on"]
	testdb.Require(t, b["amount"] == "100" && !has, "before %v", b)
}
