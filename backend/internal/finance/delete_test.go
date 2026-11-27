package finance_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/finance/accounts"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

func wantConflict(t *testing.T, err error, msg string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae) && ae.Code == "conflict" && ae.Message == msg, "want conflict %q, got %v", msg, err)
}

func (f *fixture) changeCount(id uuid.UUID) int {
	f.t.Helper()
	var n int
	err := db.WithUserTx(context.Background(), f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT count(*) FROM finance.category_changes WHERE category_id=$1`, id).Scan(&n)
	})
	testdb.Require(f.t, err == nil, "count changes: %v", err)
	return n
}

func TestDeleteCategory_Unused(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	id := f.category(categories.KindExpense, "建錯的")
	testdb.Require(t, f.changeCount(id) == 1, "create 應有紀錄")
	testdb.Require(t, f.cat.Delete(ctx, f.uid, id) == nil, "delete")
	_, err := f.cat.Get(ctx, f.uid, id)
	wantApp(t, err, "not_found", "")
	testdb.Require(t, f.changeCount(id) == 0, "變更紀錄應一併刪除")

	arch := f.category(categories.KindBudget, "封存的")
	_, err = f.cat.Archive(ctx, f.uid, arch)
	testdb.Require(t, err == nil, "archive: %v", err)
	testdb.Require(t, f.cat.Delete(ctx, f.uid, arch) == nil, "已封存可刪除")

	other := f.category(categories.KindExpense, "別人看不到")
	err = f.cat.Delete(ctx, testdb.NewUser(t, f.ev.Pool), other)
	wantApp(t, err, "not_found", "")
}

func TestDeleteCategory_Blocked(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	const used = "已有紀錄使用此分類，無法刪除"

	parent := f.category(categories.KindExpense, "上層")
	f.child(categories.KindExpense, "子", parent)
	wantConflict(t, f.cat.Delete(ctx, f.uid, parent), "有子分類，無法刪除")

	target := f.category(categories.KindExpense, "目標")
	src := f.category(categories.KindExpense, "來源")
	_, err := f.cat.Merge(ctx, f.uid, src, target)
	testdb.Require(t, err == nil, "merge: %v", err)
	wantConflict(t, f.cat.Delete(ctx, f.uid, target), "有其他分類合併到此分類，無法刪除")

	ruled := f.category(categories.KindExpense, "有規則")
	f.rule(ruled, f.fund, "2026-01-01")
	wantConflict(t, f.cat.Delete(ctx, f.uid, ruled), "預算規則使用此分類，無法刪除")
	wantConflict(t, f.cat.Delete(ctx, f.uid, f.fund), "預算規則使用此分類，無法刪除")

	exp := f.category(categories.KindExpense, "已入帳")
	f.confirmed("2026-11-01", fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"}]}`, exp))
	wantConflict(t, f.cat.Delete(ctx, f.uid, exp), used)

	tag := f.category(categories.KindTag, "標籤")
	override := f.category(categories.KindBudget, "指定預算")
	f.confirmed("2026-11-01", fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s","tag_ids":["%s"],"budget_override_id":"%s"}]}`, f.food, tag, override))
	wantConflict(t, f.cat.Delete(ctx, f.uid, tag), used)
	wantConflict(t, f.cat.Delete(ctx, f.uid, override), used)

	inc := f.category(categories.KindIncome, "獎金")
	acct := f.account("錢包", "TWD", accounts.TypeCash)
	f.confirmed("2026-11-01", fmt.Sprintf(`{"incomes":[{"amount":"10","category_id":"%s","account_id":"%s"}]}`, inc, acct))
	wantConflict(t, f.cat.Delete(ctx, f.uid, inc), used)

	a := f.category(categories.KindBudget, "甲")
	b := f.category(categories.KindBudget, "乙")
	f.confirmed("2026-11-01", fmt.Sprintf(`{"budget_entries":[{"budget_id":"%s","amount":"-5","kind":"move"},{"budget_id":"%s","amount":"5","kind":"move"}]}`, a, b))
	wantConflict(t, f.cat.Delete(ctx, f.uid, a), used)

	// 已作廢的明細仍算已有紀錄
	voided := f.category(categories.KindExpense, "已作廢")
	ev := f.confirmed("2026-11-01", fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"}]}`, voided))
	am := f.mustAmendDraft("2026-11-02", one("expense_line", f.lineID("expense_lines", ev.ID, ""), "void", ""))
	_, err = f.ev.Confirm(ctx, f.uid, am.ID)
	testdb.Require(t, err == nil, "confirm void: %v", err)
	wantConflict(t, f.cat.Delete(ctx, f.uid, voided), used)

	drafted := f.category(categories.KindExpense, "草稿用")
	_, err = f.draft(fmt.Sprintf(`{"expenses":[{"amount":"10","category_id":"%s"}]}`, drafted))
	testdb.Require(t, err == nil, "draft: %v", err)
	wantConflict(t, f.cat.Delete(ctx, f.uid, drafted), "有草稿使用此分類，請先確認或捨棄草稿")
}

func TestDeleteCategory_DiscardedDraftDoesNotBlock(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.category(categories.KindExpense, "捨棄用")
	tag := f.category(categories.KindTag, "捨棄標籤")
	override := f.category(categories.KindBudget, "捨棄預算")
	inc := f.category(categories.KindIncome, "捨棄收入")
	ev, err := f.draft(fmt.Sprintf(`{"expenses":[
		{"amount":"10","category_id":"%s"},
		{"amount":"20","category_id":"%s","tag_ids":["%s"],"budget_override_id":"%s"}],
		"incomes":[{"amount":"5","category_id":"%s"}]}`, exp, f.food, tag, override, inc))
	testdb.Require(t, err == nil, "draft: %v", err)
	testdb.Require(t, f.ev.Discard(ctx, f.uid, ev.ID) == nil, "discard")

	for _, id := range []uuid.UUID{exp, tag, override, inc} {
		testdb.Require(t, f.cat.Delete(ctx, f.uid, id) == nil, "delete %s", id)
	}
	var lines, tags, incomes int
	var overrideNull bool
	err = db.WithUserTx(ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*), bool_and(budget_override_id IS NULL) FROM finance.expense_lines WHERE event_id=$1`, ev.ID).Scan(&lines, &overrideNull); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM finance.expense_line_tags WHERE event_id=$1`, ev.ID).Scan(&tags); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM finance.income_lines WHERE event_id=$1`, ev.ID).Scan(&incomes)
	})
	testdb.Require(t, err == nil, "query: %v", err)
	testdb.Require(t, lines == 1 && overrideNull && tags == 0 && incomes == 0, "lines=%d overrideNull=%v tags=%d incomes=%d", lines, overrideNull, tags, incomes)
}

func TestDeleteCategory_DiscardedBudgetEntryDoesNotBlock(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	a := f.category(categories.KindBudget, "捨棄甲")
	ev := f.moveDraft([2]string{a.String(), "-5"}, [2]string{f.fund.String(), "5"})
	testdb.Require(t, f.ev.Discard(ctx, f.uid, ev.ID) == nil, "discard")
	testdb.Require(t, f.cat.Delete(ctx, f.uid, a) == nil, "delete")
	var n int
	err := db.WithUserTx(ctx, f.ev.Pool, f.uid, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM finance.budget_entries WHERE event_id=$1`, ev.ID).Scan(&n)
	})
	testdb.Require(t, err == nil && n == 1, "只應移除被刪預算的那筆: n=%d %v", n, err)
}
