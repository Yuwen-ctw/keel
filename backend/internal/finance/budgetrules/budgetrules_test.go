package budgetrules_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
)

type fixture struct {
	t   *testing.T
	svc *budgetrules.Service
	cat *categories.Service
	uid uuid.UUID
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	return &fixture{t: t, svc: &budgetrules.Service{Pool: pool}, cat: &categories.Service{Pool: pool}, uid: testdb.NewUser(t, pool)}
}

func (f *fixture) category(kind categories.Kind, name string, parent *uuid.UUID) uuid.UUID {
	f.t.Helper()
	c, err := f.cat.Create(context.Background(), f.uid, categories.CreateInput{Kind: kind, Name: name, ParentID: parent})
	testdb.Require(f.t, err == nil, "create category: %v", err)
	return c.ID
}

func wantApp(t *testing.T, err error, code, field string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr, got %v", err)
	testdb.Require(t, ae.Code == code && ae.Field == field, "want %s/%s, got %s/%s (%s)", code, field, ae.Code, ae.Field, ae.Message)
}

func (f *fixture) lookup(expense uuid.UUID, on string) (budget, rule *uuid.UUID) {
	f.t.Helper()
	err := db.WithUserTx(context.Background(), f.svc.Pool, f.uid, func(tx pgx.Tx) error {
		var err error
		budget, rule, err = budgetrules.Lookup(context.Background(), tx, expense, on)
		return err
	})
	testdb.Require(f.t, err == nil, "lookup: %v", err)
	return budget, rule
}

func TestRule_CreateAndList(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.category(categories.KindExpense, "諮商", nil)
	bud := f.category(categories.KindBudget, "投資儲蓄", nil)
	r, err := f.svc.Create(ctx, f.uid, exp, bud, "2026-01-01")
	testdb.Require(t, err == nil, "create: %v", err)
	testdb.Require(t, r.ExpenseCategoryID == exp && r.BudgetID == bud && r.EffectiveFrom == "2026-01-01", "got %+v", r)

	list, err := f.svc.List(ctx, f.uid)
	testdb.Require(t, err == nil && len(list) == 1 && list[0].ID == r.ID, "list: %v %+v", err, list)

	other := testdb.NewUser(t, f.svc.Pool)
	list, err = f.svc.List(ctx, other)
	testdb.Require(t, err == nil && len(list) == 0, "other user list: %v %+v", err, list)
}

func TestRule_DuplicateIsConflict(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.category(categories.KindExpense, "伙食", nil)
	a := f.category(categories.KindBudget, "生活伙食", nil)
	b := f.category(categories.KindBudget, "娛樂學習", nil)
	_, err := f.svc.Create(ctx, f.uid, exp, a, "2026-01-01")
	testdb.Require(t, err == nil, "create: %v", err)
	_, err = f.svc.Create(ctx, f.uid, exp, b, "2026-01-01")
	wantApp(t, err, "conflict", "")
	_, err = f.svc.Create(ctx, f.uid, exp, b, "2026-10-01")
	testdb.Require(t, err == nil, "different date: %v", err)
}

func TestRule_ValidatesInput(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.category(categories.KindExpense, "伙食", nil)
	bud := f.category(categories.KindBudget, "生活伙食", nil)

	_, err := f.svc.Create(ctx, f.uid, bud, bud, "2026-01-01")
	wantApp(t, err, "invalid", "expense_category_id")
	_, err = f.svc.Create(ctx, f.uid, exp, exp, "2026-01-01")
	wantApp(t, err, "invalid", "budget_id")
	_, err = f.svc.Create(ctx, f.uid, uuid.New(), bud, "2026-01-01")
	wantApp(t, err, "invalid", "expense_category_id")
	_, err = f.svc.Create(ctx, f.uid, exp, uuid.New(), "2026-01-01")
	wantApp(t, err, "invalid", "budget_id")
	_, err = f.svc.Create(ctx, f.uid, exp, bud, "2026/01/01")
	wantApp(t, err, "invalid", "effective_from")

	_, err = f.cat.Archive(ctx, f.uid, bud)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = f.svc.Create(ctx, f.uid, exp, bud, "2026-01-01")
	wantApp(t, err, "invalid", "budget_id")

	// 他人的分類視為不存在。
	other := testdb.NewUser(t, f.svc.Pool)
	otherBud, err := f.cat.Create(ctx, other, categories.CreateInput{Kind: categories.KindBudget, Name: "別人的預算"})
	testdb.Require(t, err == nil, "other category: %v", err)
	_, err = f.svc.Create(ctx, f.uid, exp, otherBud.ID, "2026-01-01")
	wantApp(t, err, "invalid", "budget_id")
}

func TestLookup_EffectiveDateParentAndNone(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	life := f.category(categories.KindExpense, "生活", nil)
	medical := f.category(categories.KindExpense, "醫療", &life)
	meal := f.category(categories.KindExpense, "伙食", &life)
	lonely := f.category(categories.KindExpense, "其他", nil)
	a := f.category(categories.KindBudget, "生活伙食", nil)
	b := f.category(categories.KindBudget, "娛樂學習", nil)
	parentRule, err := f.svc.Create(ctx, f.uid, life, a, "2026-01-01")
	testdb.Require(t, err == nil, "rule: %v", err)
	mealRule, err := f.svc.Create(ctx, f.uid, meal, b, "2026-10-01")
	testdb.Require(t, err == nil, "rule: %v", err)

	bud, rule := f.lookup(medical, "2026-09-01")
	testdb.Require(t, bud != nil && *bud == a && *rule == parentRule.ID, "medical → parent rule, got %v %v", bud, rule)
	// 子類的規則尚未生效時，改用上層分類的規則。
	bud, rule = f.lookup(meal, "2026-09-30")
	testdb.Require(t, bud != nil && *bud == a && *rule == parentRule.ID, "meal before own rule, got %v %v", bud, rule)
	bud, rule = f.lookup(meal, "2026-10-01")
	testdb.Require(t, bud != nil && *bud == b && *rule == mealRule.ID, "meal own rule, got %v %v", bud, rule)
	bud, _ = f.lookup(life, "2025-12-31")
	testdb.Require(t, bud == nil, "before effective date, got %v", bud)
	bud, rule = f.lookup(lonely, "2026-09-01")
	testdb.Require(t, bud == nil && rule == nil, "no rule, got %v %v", bud, rule)
}

func TestLookup_FollowsMergedCategory(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	oldCat := f.category(categories.KindExpense, "舊伙食", nil)
	newCat := f.category(categories.KindExpense, "伙食", nil)
	bud := f.category(categories.KindBudget, "生活伙食", nil)
	r, err := f.svc.Create(ctx, f.uid, oldCat, bud, "2026-01-01")
	testdb.Require(t, err == nil, "rule: %v", err)
	_, err = f.cat.Merge(ctx, f.uid, oldCat, newCat)
	testdb.Require(t, err == nil, "merge: %v", err)

	// 合併後，新舊分類的支出都對應到原本設在舊分類上的規則。
	for _, c := range []uuid.UUID{oldCat, newCat} {
		got, rule := f.lookup(c, "2026-09-01")
		testdb.Require(t, got != nil && *got == bud && *rule == r.ID, "lookup %s → %v %v", c, got, rule)
	}
}

// 上層分類被合併後，子類的支出仍透過「解析後的上層」找到規則（設在合併目標或來源上都可以）。
func TestLookup_ChildOfMergedParent(t *testing.T) {
	ctx := context.Background()
	for _, ruleOnSource := range []bool{false, true} {
		f := setup(t)
		a := f.category(categories.KindExpense, "生活", nil)
		c := f.category(categories.KindExpense, "伙食", &a)
		b := f.category(categories.KindExpense, "日常", nil)
		bud := f.category(categories.KindBudget, "生活費", nil)
		target := b
		if ruleOnSource {
			target = a
		}
		r, err := f.svc.Create(ctx, f.uid, target, bud, "2026-01-01")
		testdb.Require(t, err == nil, "rule: %v", err)
		_, err = f.cat.Merge(ctx, f.uid, a, b)
		testdb.Require(t, err == nil, "merge: %v", err)
		got, rule := f.lookup(c, "2026-09-01")
		testdb.Require(t, got != nil && *got == bud && *rule == r.ID, "ruleOnSource=%v: lookup child → %v %v", ruleOnSource, got, rule)
	}
}

func TestBudgetRulesTx_RollsBackWithCaller(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	exp := f.category(categories.KindExpense, "諮商", nil)
	bud := f.category(categories.KindBudget, "投資儲蓄", nil)
	errRollback := errors.New("rollback for test")
	err := db.WithUserTx(ctx, f.svc.Pool, f.uid, func(tx pgx.Tx) error {
		if _, err := f.svc.CreateTx(ctx, tx, f.uid, exp, bud, "2026-01-01"); err != nil {
			return err
		}
		return errRollback
	})
	testdb.Require(t, errors.Is(err, errRollback), "want rollback error, got %v", err)
	list, err := f.svc.List(ctx, f.uid)
	testdb.Require(t, err == nil && len(list) == 0, "rule should roll back: %v %+v", err, list)
}
