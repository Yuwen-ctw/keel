package finance_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"keel/internal/core/events"
	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/platform/testdb"
)

func (f *fixture) replace(id uuid.UUID, lines string) error {
	_, err := f.ev.ReplaceDraft(context.Background(), f.uid, id, events.CreateInput{
		Kind: "general", OccurredOn: "2026-11-01", Source: events.Source{Type: "manual"},
		Payload: map[string]json.RawMessage{"finance": json.RawMessage(lines)},
	})
	return err
}

func (f *fixture) archive(id uuid.UUID) {
	f.t.Helper()
	_, err := f.cat.Archive(context.Background(), f.uid, id)
	testdb.Require(f.t, err == nil, "archive: %v", err)
}

// 草稿原本就引用的已封存分類：改其他欄位可存，確認可入帳；新加已封存分類仍擋下。
func TestExistingRefs_DraftKeepsArchivedCategory(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	old := f.category(categories.KindExpense, "舊分類")
	ev, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s","tag_ids":["%s"]}]}`, old, f.tag))
	testdb.Require(t, err == nil, "draft: %v", err)
	f.archive(old)
	f.archive(f.tag)

	err = f.replace(ev.ID, fmt.Sprintf(`{"expenses":[{"amount":"20","category_id":"%s","tag_ids":["%s"]}]}`, old, f.tag))
	testdb.Require(t, err == nil, "改金額應可存: %v", err)
	_, err = f.ev.Confirm(ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "應可確認: %v", err)

	ev2, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"}]}`, f.food))
	testdb.Require(t, err == nil, "draft2: %v", err)
	err = f.replace(ev2.ID, fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"},{"amount":"5","category_id":"%s"}]}`, f.food, old))
	wantApp(t, err, "invalid", "expenses[1].category_id")
	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"}]}`, old))
	wantApp(t, err, "invalid", "expenses[0].category_id")
}

// 同一份草稿：已封存分類不能擴散到其他明細（新增一筆或把別筆改成它都擋下）。
func TestExistingRefs_ArchivedCategoryDoesNotSpreadWithinDraft(t *testing.T) {
	f := setup(t)
	old := f.category(categories.KindExpense, "舊分類")
	ev, err := f.draft(fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"},{"amount":"5","category_id":"%s"}]}`, old, f.food))
	testdb.Require(t, err == nil, "draft: %v", err)
	f.archive(old)

	err = f.replace(ev.ID, fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"},{"amount":"5","category_id":"%s"}]}`, old, old))
	wantApp(t, err, "invalid", "expenses[1].category_id")
	err = f.replace(ev.ID, fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"},{"amount":"5","category_id":"%s"},{"amount":"1","category_id":"%s"}]}`, old, f.food, old))
	wantApp(t, err, "invalid", "expenses[2].category_id")
	// 調換順序仍是原本的一次引用
	err = f.replace(ev.ID, fmt.Sprintf(`{"expenses":[{"amount":"5","category_id":"%s"},{"amount":"12","category_id":"%s"}]}`, f.food, old))
	testdb.Require(t, err == nil, "reorder: %v", err)
}

// 修改提案：支出原本指定的預算已封存，改金額可存可確認；改成另一個已封存預算仍擋下。
func TestExistingRefs_AmendmentKeepsArchivedBudget(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	o := f.category(categories.KindBudget, "原預算")
	p := f.category(categories.KindBudget, "另一預算")
	ev := f.confirmed("2026-11-01", fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s","budget_override_id":"%s"}]}`, f.food, o))
	line := f.lineID("expense_lines", ev.ID, "")
	f.archive(o)
	f.archive(p)

	am := f.mustAmendDraft("2026-11-02", one("expense_line", line, "update", fmt.Sprintf(`{"amount":"20","budget_override_id":"%s"}`, o)))
	_, err := f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "應可確認: %v", err)

	_, err = f.amendDraft("2026-11-03", one("expense_line", line, "update", fmt.Sprintf(`{"budget_override_id":"%s"}`, p)))
	wantApp(t, err, "invalid", "amendments[0].set.budget_override_id")
}

// 已關閉證券帳戶：草稿原本就有的交易可保留；新草稿擋下。
func TestExistingRefs_ClosedBrokerageKeptInDraft(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	acct := f.account("券商", "TWD", accounts.TypeBrokerage)
	ev, err := f.draft(trades(tradeSym(acct, "2330", "equity", "1")))
	testdb.Require(t, err == nil, "draft: %v", err)
	closed := "closed"
	_, err = f.acc.Update(ctx, f.uid, acct, nil, nil, &closed)
	testdb.Require(t, err == nil, "close: %v", err)

	err = f.replace(ev.ID, trades(tradeSym(acct, "2330", "equity", "2")))
	testdb.Require(t, err == nil, "改數量應可存: %v", err)
	_, err = f.draft(trades(tradeSym(acct, "2330", "equity", "1")))
	wantApp(t, err, "invalid", "trades[0].account_id")
}
