package settingsdraft_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/metrics"
	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance/budgetrules"
	"keel/internal/finance/categories"
	"keel/internal/platform/apperr"
	"keel/internal/platform/db"
	"keel/internal/platform/testdb"
	"keel/internal/server"
	"keel/internal/settingsdraft"
)

type fixture struct {
	t     *testing.T
	ctx   context.Context
	pool  *pgxpool.Pool
	ev    *events.Service
	cat   *categories.Service
	rules *budgetrules.Service
	met   *metrics.Service
	uid   uuid.UUID
}

func setup(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	return &fixture{
		t: t, ctx: context.Background(), pool: pool,
		ev:    &events.Service{Pool: pool, Modules: server.EventModules(pool)},
		cat:   &categories.Service{Pool: pool},
		rules: &budgetrules.Service{Pool: pool},
		met:   &metrics.Service{Pool: pool},
		uid:   testdb.NewUser(t, pool),
	}
}

func (f *fixture) category(kind categories.Kind, name string) categories.Category {
	f.t.Helper()
	c, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: kind, Name: name})
	testdb.Require(f.t, err == nil, "create category %s: %v", name, err)
	return c
}

func (f *fixture) getCat(id uuid.UUID) categories.Category {
	f.t.Helper()
	c, err := f.cat.Get(f.ctx, f.uid, id)
	testdb.Require(f.t, err == nil, "get category: %v", err)
	return c
}

// ratio 回傳以 expense 分類為分子、income 分類為分母的比率定義 JSON。
func ratio(name string, exp, inc uuid.UUID) string {
	return fmt.Sprintf(`{"kind":"ratio","name":%q,"numerator":[{"sign":1,"source":"expense","filter":{"category_ids":[%q]}}],`+
		`"denominator":[{"sign":1,"source":"income","filter":{"category_ids":[%q]}}]}`, name, exp, inc)
}

func (f *fixture) metric(name string, exp, inc uuid.UUID) metrics.Definition {
	f.t.Helper()
	var d metrics.Definition
	testdb.Require(f.t, json.Unmarshal([]byte(ratio(name, exp, inc)), &d) == nil, "decode def")
	out, err := f.met.Create(f.ctx, f.uid, d)
	testdb.Require(f.t, err == nil, "create metric: %v", err)
	return out
}

func (f *fixture) createAs(uid uuid.UUID, kind, payload string) (events.Event, error) {
	return f.ev.CreateDraft(f.ctx, uid, events.CreateInput{
		Kind: kind, OccurredOn: "2026-11-27",
		Payload: map[string]json.RawMessage{settingsdraft.ModuleName: json.RawMessage(payload)},
	})
}

func (f *fixture) propose(ops string) (events.Event, error) {
	return f.createAs(f.uid, settingsdraft.Kind, `{"ops":`+ops+`}`)
}

func (f *fixture) mustPropose(ops string) events.Event {
	f.t.Helper()
	ev, err := f.propose(ops)
	testdb.Require(f.t, err == nil, "propose %s: %v", ops, err)
	return ev
}

func (f *fixture) mustConfirm(id uuid.UUID) events.Event {
	f.t.Helper()
	ev, err := f.ev.Confirm(f.ctx, f.uid, id)
	testdb.Require(f.t, err == nil, "confirm: %v", err)
	return ev
}

func contentOf(t *testing.T, ev events.Event) settingsdraft.Content {
	t.Helper()
	var c settingsdraft.Content
	raw := ev.Payload[settingsdraft.ModuleName]
	testdb.Require(t, raw != nil, "no settings payload: %+v", ev.Payload)
	testdb.Require(t, json.Unmarshal(raw, &c) == nil, "decode content %s", raw)
	return c
}

func wantApp(t *testing.T, err error, code, field string) {
	t.Helper()
	var ae *apperr.Error
	testdb.Require(t, errors.As(err, &ae), "want apperr, got %v", err)
	testdb.Require(t, ae.Code == code && ae.Field == field, "want %s/%s, got %s/%s (%s)", code, field, ae.Code, ae.Field, ae.Message)
}

func (f *fixture) status(id uuid.UUID) string {
	f.t.Helper()
	ev, err := f.ev.Get(f.ctx, f.uid, id)
	testdb.Require(f.t, err == nil, "get event: %v", err)
	return ev.Status
}

func TestCreate_EachOpApplies(t *testing.T) {
	t.Run("category_create", func(t *testing.T) {
		f := setup(t)
		parent := f.category(categories.KindExpense, "生活")
		ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_create","kind":"expense","name":"外食","parent_id":%q,"nature":"business_cost"}]`, parent.ID))
		list, _ := f.cat.List(f.ctx, f.uid, categories.KindExpense)
		testdb.Require(t, len(list) == 1, "draft must not apply: %+v", list)
		f.mustConfirm(ev.ID)
		list, _ = f.cat.List(f.ctx, f.uid, categories.KindExpense)
		testdb.Require(t, len(list) == 2 && list[1].Name == "外食" && list[1].ParentID != nil && *list[1].ParentID == parent.ID &&
			list[1].Nature != nil && *list[1].Nature == categories.NatureBusinessCost, "after confirm: %+v", list)
	})
	t.Run("category_rename", func(t *testing.T) {
		f := setup(t)
		a := f.category(categories.KindExpense, "餐飲")
		ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"飲食"}]`, a.ID))
		testdb.Require(t, f.getCat(a.ID).Name == "餐飲", "draft must not apply")
		f.mustConfirm(ev.ID)
		testdb.Require(t, f.getCat(a.ID).Name == "飲食", "renamed: %+v", f.getCat(a.ID))
	})
	t.Run("category_merge", func(t *testing.T) {
		f := setup(t)
		a := f.category(categories.KindExpense, "外食")
		b := f.category(categories.KindExpense, "餐飲")
		ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_merge","id":%q,"into":%q}]`, a.ID, b.ID))
		testdb.Require(t, f.getCat(a.ID).MergedInto == nil, "draft must not apply")
		f.mustConfirm(ev.ID)
		got := f.getCat(a.ID)
		testdb.Require(t, got.MergedInto != nil && *got.MergedInto == b.ID, "merged: %+v", got)
	})
	t.Run("category_archive", func(t *testing.T) {
		f := setup(t)
		a := f.category(categories.KindExpense, "外食")
		ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_archive","id":%q}]`, a.ID))
		testdb.Require(t, f.getCat(a.ID).Status == "active", "draft must not apply")
		f.mustConfirm(ev.ID)
		testdb.Require(t, f.getCat(a.ID).Status == "archived", "archived: %+v", f.getCat(a.ID))
	})
	t.Run("budget_rule_create", func(t *testing.T) {
		f := setup(t)
		e := f.category(categories.KindExpense, "外食")
		b := f.category(categories.KindBudget, "生活費")
		ev := f.mustPropose(fmt.Sprintf(`[{"op":"budget_rule_create","expense_category_id":%q,"budget_id":%q,"effective_from":"2026-12-01"}]`, e.ID, b.ID))
		rs, _ := f.rules.List(f.ctx, f.uid)
		testdb.Require(t, len(rs) == 0, "draft must not apply: %+v", rs)
		f.mustConfirm(ev.ID)
		rs, _ = f.rules.List(f.ctx, f.uid)
		testdb.Require(t, len(rs) == 1 && rs[0].ExpenseCategoryID == e.ID && rs[0].BudgetID == b.ID && rs[0].EffectiveFrom == "2026-12-01", "rules: %+v", rs)
	})
	t.Run("metric_create", func(t *testing.T) {
		f := setup(t)
		e := f.category(categories.KindExpense, "外食")
		i := f.category(categories.KindIncome, "薪資")
		ev := f.mustPropose(`[{"op":"metric_create","definition":` + ratio("外食比", e.ID, i.ID) + `}]`)
		count := func() int {
			var n int
			err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
				return tx.QueryRow(f.ctx, `SELECT count(*) FROM analytics.metric_definitions WHERE name='外食比'`).Scan(&n)
			})
			testdb.Require(t, err == nil, "count: %v", err)
			return n
		}
		testdb.Require(t, count() == 0, "draft must not apply")
		f.mustConfirm(ev.ID)
		testdb.Require(t, count() == 1, "metric created")
	})
	t.Run("metric_update", func(t *testing.T) {
		f := setup(t)
		e := f.category(categories.KindExpense, "外食")
		i := f.category(categories.KindIncome, "薪資")
		m := f.metric("外食比", e.ID, i.ID)
		ev := f.mustPropose(fmt.Sprintf(`[{"op":"metric_update","id":%q,"definition":%s}]`, m.ID, ratio("餐費比", e.ID, i.ID)))
		got, _ := f.met.Get(f.ctx, f.uid, m.ID)
		testdb.Require(t, got.Name == "外食比", "draft must not apply")
		c := contentOf(t, ev)
		testdb.Require(t, c.Metrics[m.ID.String()].Name == "外食比", "draft shows current definition: %+v", c.Metrics)
		f.mustConfirm(ev.ID)
		got, _ = f.met.Get(f.ctx, f.uid, m.ID)
		testdb.Require(t, got.Name == "餐費比", "updated: %+v", got)
	})
	t.Run("metric_archive", func(t *testing.T) {
		f := setup(t)
		e := f.category(categories.KindExpense, "外食")
		i := f.category(categories.KindIncome, "薪資")
		m := f.metric("外食比", e.ID, i.ID)
		ev := f.mustPropose(fmt.Sprintf(`[{"op":"metric_archive","id":%q}]`, m.ID))
		got, _ := f.met.Get(f.ctx, f.uid, m.ID)
		testdb.Require(t, got.Status == "active", "draft must not apply")
		f.mustConfirm(ev.ID)
		got, _ = f.met.Get(f.ctx, f.uid, m.ID)
		testdb.Require(t, got.Status == "archived", "archived: %+v", got)
	})
}

func TestConfirm_OpsInOrderAllOrNothing(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "餐飲")
	b := f.category(categories.KindExpense, "交通")
	_, err := f.cat.Archive(f.ctx, f.uid, b.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	ops := fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"X"},{"op":"category_archive","id":%q}]`, a.ID, b.ID)
	_, err = f.propose(ops)
	wantApp(t, err, "invalid", "ops[1].id")

	c := f.category(categories.KindExpense, "購物")
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"X"},{"op":"category_archive","id":%q}]`, a.ID, c.ID))
	_, err = f.cat.Archive(f.ctx, f.uid, c.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, ev.ID)
	wantApp(t, err, "invalid", "ops[1].id")
	testdb.Require(t, f.getCat(a.ID).Name == "餐飲", "A must keep its name: %+v", f.getCat(a.ID))
	testdb.Require(t, f.status(ev.ID) == "draft", "event must stay draft")
}

func TestRefs(t *testing.T) {
	f := setup(t)
	bud := f.category(categories.KindBudget, "生活費")
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_create","ref":"n1","kind":"expense","name":"外食"},`+
		`{"op":"budget_rule_create","expense_category_id":"ref:n1","budget_id":%q,"effective_from":"2026-12-01"}]`, bud.ID))
	got := f.mustConfirm(ev.ID)
	rs, _ := f.rules.List(f.ctx, f.uid)
	testdb.Require(t, len(rs) == 1, "rules: %+v", rs)
	created := f.getCat(rs[0].ExpenseCategoryID)
	testdb.Require(t, created.Name == "外食" && created.Kind == categories.KindExpense, "rule points to new category: %+v", created)
	c := contentOf(t, got)
	testdb.Require(t, c.Refs["n1"] == created.ID.String(), "refs: %+v", c.Refs)
	testdb.Require(t, c.Names[created.ID.String()] == "外食", "names: %+v", c.Names)

	_, err := f.propose(`[{"op":"category_create","ref":"n1","kind":"expense","name":"甲"},{"op":"category_create","ref":"n1","kind":"expense","name":"乙"}]`)
	wantApp(t, err, "invalid", "ops[1].ref")

	_, err = f.propose(fmt.Sprintf(`[{"op":"budget_rule_create","expense_category_id":"ref:n1","budget_id":%q,"effective_from":"2026-12-01"},`+
		`{"op":"category_create","ref":"n1","kind":"expense","name":"外食2"}]`, bud.ID))
	wantApp(t, err, "invalid", "ops[0].expense_category_id")

	_, err = f.propose(`[{"op":"category_create","kind":"expense","name":"子類","parent_id":"ref:nope"}]`)
	wantApp(t, err, "invalid", "ops[0].parent_id")
}

func TestConfirm_TargetArchivedAfterDraft(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "餐飲")
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"飲食"}]`, a.ID))
	_, err := f.cat.Archive(f.ctx, f.uid, a.ID)
	testdb.Require(t, err == nil, "archive: %v", err)
	_, err = f.ev.Confirm(f.ctx, f.uid, ev.ID)
	wantApp(t, err, "invalid", "ops[0].id")
	testdb.Require(t, f.status(ev.ID) == "draft", "event must stay draft")
}

func TestConfirm_TargetMergedRejected(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "外食")
	b := f.category(categories.KindExpense, "餐飲")
	_, err := f.cat.Merge(f.ctx, f.uid, a.ID, b.ID)
	testdb.Require(t, err == nil, "merge: %v", err)
	_, err = f.propose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"吃"}]`, a.ID))
	wantApp(t, err, "invalid", "ops[0].id")
	c := f.category(categories.KindExpense, "購物")
	_, err = f.propose(fmt.Sprintf(`[{"op":"category_merge","id":%q,"into":%q}]`, c.ID, a.ID))
	wantApp(t, err, "invalid", "ops[0].into")
	inc := f.category(categories.KindIncome, "薪資")
	_, err = f.propose(fmt.Sprintf(`[{"op":"category_merge","id":%q,"into":%q}]`, c.ID, inc.ID))
	wantApp(t, err, "invalid", "ops[0].into")
}

func TestConfirm_RenameThenMerge(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	f.ctx = ctx
	a := f.category(categories.KindExpense, "外食")
	b := f.category(categories.KindExpense, "餐飲")
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"X"},{"op":"category_merge","id":%q,"into":%q}]`, a.ID, a.ID, b.ID))
	f.mustConfirm(ev.ID)
	got := f.getCat(a.ID)
	testdb.Require(t, got.Name == "X" && got.MergedInto != nil && *got.MergedInto == b.ID, "got %+v", got)
}

func TestReadDraft_ConfirmedShowsAppliedNames(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "餐飲")
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"飲食"},`+
		`{"op":"category_create","ref":"n1","kind":"expense","name":"宵夜","parent_id":%q}]`, a.ID, a.ID))
	f.mustConfirm(ev.ID)
	_, err := f.cat.Rename(f.ctx, f.uid, a.ID, "吃")
	testdb.Require(t, err == nil, "rename: %v", err)
	got, err := f.ev.Get(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	c := contentOf(t, got)
	testdb.Require(t, c.Names[a.ID.String()] == "餐飲", "names: %+v", c.Names)
	testdb.Require(t, c.Applied, "applied")
	n1, ok := c.Refs["n1"]
	testdb.Require(t, ok && c.Names[n1] == "宵夜", "refs %+v names %+v", c.Refs, c.Names)
	testdb.Require(t, len(c.Ops) == 2 && c.Ops[0].Op == "category_rename", "ops: %+v", c.Ops)
}

func TestReadDraft_DraftShowsCurrentNames(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "餐飲")
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"飲食"}]`, a.ID))
	c := contentOf(t, ev)
	testdb.Require(t, c.Names[a.ID.String()] == "餐飲" && !c.Applied && len(c.Refs) == 0, "content: %+v", c)
	_, err := f.cat.Rename(f.ctx, f.uid, a.ID, "吃")
	testdb.Require(t, err == nil, "rename: %v", err)
	got, err := f.ev.Get(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	c = contentOf(t, got)
	testdb.Require(t, c.Names[a.ID.String()] == "吃", "names follow current data: %+v", c.Names)
}

func TestNames_IncludeDefinitionCategories(t *testing.T) {
	f := setup(t)
	e := f.category(categories.KindExpense, "外食")
	i := f.category(categories.KindIncome, "薪資")
	ev := f.mustPropose(`[{"op":"metric_create","definition":` + ratio("外食比", e.ID, i.ID) + `}]`)
	c := contentOf(t, ev)
	testdb.Require(t, c.Names[e.ID.String()] == "外食" && c.Names[i.ID.String()] == "薪資", "draft names: %+v", c.Names)

	got := f.mustConfirm(ev.ID)
	c = contentOf(t, got)
	testdb.Require(t, c.Names[e.ID.String()] == "外食" && c.Names[i.ID.String()] == "薪資", "confirmed names: %+v", c.Names)

	m := f.metric("甲", e.ID, i.ID)
	f2 := f.mustPropose(fmt.Sprintf(`[{"op":"metric_update","id":%q,"definition":%s}]`, m.ID, ratio("乙", e.ID, i.ID)))
	c = contentOf(t, f.mustConfirm(f2.ID))
	testdb.Require(t, c.Names[e.ID.String()] == "外食" && c.Names[i.ID.String()] == "薪資", "update names: %+v", c.Names)
}

func TestContentImmutableAfterConfirm(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "餐飲")
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"飲食"}]`, a.ID))
	f.mustConfirm(ev.ID)
	err := db.WithUserTx(f.ctx, f.pool, f.uid, func(tx pgx.Tx) error {
		_, err := tx.Exec(f.ctx, `UPDATE core.events SET content='{"ops":[]}' WHERE id=$1`, ev.ID)
		return err
	})
	testdb.Require(t, err != nil, "content must not change after confirm")
}

func TestValidation(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "餐飲")
	b := f.category(categories.KindExpense, "交通")

	_, err := f.propose(`[]`)
	wantApp(t, err, "invalid", "ops")

	_, err = f.createAs(f.uid, settingsdraft.Kind, `{}`)
	wantApp(t, err, "invalid", "ops")

	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf(`{"op":"category_rename","id":%q,"name":"n%d"}`, a.ID, i)
	}
	_, err = f.propose("[" + strings.Join(many, ",") + "]")
	wantApp(t, err, "invalid", "ops")

	_, err = f.propose(`[{"op":"category_delete","id":"` + a.ID.String() + `"}]`)
	wantApp(t, err, "invalid", "ops[0].op")

	_, err = f.propose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"X","into":%q}]`, a.ID, b.ID))
	wantApp(t, err, "invalid", "ops[0]")

	_, err = f.propose(fmt.Sprintf(`[{"op":"category_rename","id":%q}]`, a.ID))
	wantApp(t, err, "invalid", "ops[0].name")

	_, err = f.propose(`[{"op":"category_rename","id":"not-a-uuid","name":"X"}]`)
	wantApp(t, err, "invalid", "ops[0].id")

	_, err = f.propose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"X","bogus":1}]`, a.ID))
	wantApp(t, err, "invalid", "ops[0]")

	_, err = f.propose(`[{"op":"metric_create","definition":{"kind":"ratio","name":"x","bogus":1}}]`)
	wantApp(t, err, "invalid", "ops[0].definition")

	_, err = f.propose(`[{"op":"metric_create","definition":{"kind":"ratio","name":"x","numerator":[],"denominator":[]}}]`)
	wantApp(t, err, "invalid", "ops[0].definition.numerator")

	// 服務本身的驗證錯誤也帶上 op 位置。
	_, err = f.propose(`[{"op":"category_create","kind":"expense","name":"  "}]`)
	wantApp(t, err, "invalid", "ops[0].name")

	// settings_change 不可夾帶財務明細。
	_, err = f.ev.CreateDraft(f.ctx, f.uid, events.CreateInput{
		Kind: settingsdraft.Kind, OccurredOn: "2026-11-27",
		Payload: map[string]json.RawMessage{
			settingsdraft.ModuleName: json.RawMessage(fmt.Sprintf(`{"ops":[{"op":"category_archive","id":%q}]}`, a.ID)),
			"finance":                json.RawMessage(fmt.Sprintf(`{"expenses":[{"category_id":%q,"amount":"10"}]}`, a.ID)),
		},
	})
	wantApp(t, err, "invalid", "expenses")

	// 其他種類不可帶 settings payload。
	_, err = f.createAs(f.uid, "general", fmt.Sprintf(`{"ops":[{"op":"category_archive","id":%q}]}`, a.ID))
	wantApp(t, err, "invalid", "payload")

	// 驗證失敗時不留下任何變更。
	testdb.Require(t, f.getCat(a.ID).Name == "餐飲" && f.getCat(a.ID).Status == "active", "no side effects")
}

func TestRLS(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "餐飲")
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"飲食"}]`, a.ID))
	other := testdb.NewUser(t, f.pool)

	_, err := f.ev.Get(f.ctx, other, ev.ID)
	wantApp(t, err, "not_found", "")
	_, err = f.ev.Confirm(f.ctx, other, ev.ID)
	wantApp(t, err, "not_found", "")
	testdb.Require(t, f.getCat(a.ID).Name == "餐飲", "other user must not apply")

	_, err = f.createAs(other, settingsdraft.Kind, fmt.Sprintf(`{"ops":[{"op":"category_rename","id":%q,"name":"偷改"}]}`, a.ID))
	wantApp(t, err, "invalid", "ops[0].id")
}

func TestSettingsDraft_CreateUSDBudget(t *testing.T) {
	f := setup(t)
	ev := f.mustPropose(`[{"op":"category_create","kind":"budget","name":"旅遊","currency":"USD"}]`)
	f.mustConfirm(ev.ID)
	list, _ := f.cat.List(f.ctx, f.uid, categories.KindBudget)
	testdb.Require(t, len(list) == 1 && list[0].Currency != nil && *list[0].Currency == "USD", "after confirm: %+v", list)
}

// --- 飲食：營養素門檻與食物庫 ---

const noodleJSON = `{"kind":"packaged","name":"麵線","base_amount":"100","base_unit":"g","nutrients":{"energy":"350"},"source":"label","units":[{"name":"把","amount":"90"}]}`

func (f *fixture) foodByName(name string) diet.Food {
	f.t.Helper()
	list, err := (&diet.FoodService{Pool: f.pool}).Search(f.ctx, f.uid, name, 10)
	testdb.Require(f.t, err == nil && len(list) == 1, "search %s: %v %+v", name, err, list)
	return list[0]
}

func TestSettings_NutrientTargetSet(t *testing.T) {
	f := setup(t)
	ev := f.mustPropose(`[{"op":"nutrient_target_set","nutrient":"protein","min":"90"},{"op":"nutrient_target_set","nutrient":"sodium","max":"2300"}]`)
	ts := &diet.TargetService{Pool: f.pool}
	got, _ := ts.List(f.ctx, f.uid)
	testdb.Require(t, len(got) == 0, "draft must not apply: %+v", got)
	f.mustConfirm(ev.ID)
	got, err := ts.List(f.ctx, f.uid)
	testdb.Require(t, err == nil && len(got) == 2, "targets: %v %+v", err, got)
	testdb.Require(t, got[0].Nutrient == "protein" && got[0].Min.Equal(decimal.NewFromInt(90)) && got[0].Max == nil, "protein: %+v", got[0])
	// 兩者都省略代表清除
	ev = f.mustPropose(`[{"op":"nutrient_target_set","nutrient":"protein"}]`)
	f.mustConfirm(ev.ID)
	got, _ = ts.List(f.ctx, f.uid)
	testdb.Require(t, len(got) == 1 && got[0].Nutrient == "sodium", "cleared: %+v", got)
}

func TestSettings_UnknownNutrient(t *testing.T) {
	f := setup(t)
	_, err := f.propose(`[{"op":"nutrient_target_set","nutrient":"vitamin_c","min":"1"}]`)
	wantApp(t, err, "invalid", "ops[0].nutrient")
	_, err = f.propose(`[{"op":"nutrient_target_set","nutrient":"protein","min":"9","max":"1"}]`)
	wantApp(t, err, "invalid", "ops[0].min")
	_, err = f.propose(`[{"op":"nutrient_target_set","nutrient":"protein","min":"abc"}]`)
	wantApp(t, err, "invalid", "ops[0].min")
}

func TestSettings_FoodCreateRecipeWithRefs(t *testing.T) {
	f := setup(t)
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"food_create","ref":"noodle","food":%s},
{"op":"food_create","food":{"kind":"recipe","name":"肉醬麵","base_amount":"1","base_unit":"碗","source":"user","ingredients":[{"food_id":"ref:noodle","quantity":"1","unit":"把"}]}}]`, noodleJSON))
	testdb.Require(t, len(contentOf(t, ev).Refs) == 0, "no refs before confirm")
	list, _ := (&diet.FoodService{Pool: f.pool}).Search(f.ctx, f.uid, "麵", 10)
	testdb.Require(t, len(list) == 0, "draft must not apply: %+v", list)
	done := f.mustConfirm(ev.ID)
	c := contentOf(t, done)
	nd := f.foodByName("麵線")
	testdb.Require(t, c.Applied && c.Refs["noodle"] == nd.ID.String() && c.Names[nd.ID.String()] == "麵線", "content: %+v", c)
	r := f.foodByName("肉醬麵")
	got, err := (&diet.FoodService{Pool: f.pool}).Get(f.ctx, f.uid, r.ID)
	testdb.Require(t, err == nil && got.Nutrients.Energy.Equal(decimal.NewFromInt(315)) && len(got.Ingredients) == 1 && got.Ingredients[0].FoodID == nd.ID,
		"recipe: %v %+v", err, got)
}

func TestSettings_FoodRefErrors(t *testing.T) {
	f := setup(t)
	recipe := `{"kind":"recipe","name":"麵","base_amount":"1","base_unit":"碗","source":"user","ingredients":[{"food_id":"ref:noodle","quantity":"1","unit":"把"}]}`
	// 前向參照
	_, err := f.propose(fmt.Sprintf(`[{"op":"food_create","food":%s},{"op":"food_create","ref":"noodle","food":%s}]`, recipe, noodleJSON))
	wantApp(t, err, "invalid", "ops[0].food.ingredients[0].food_id")
	// 食物代稱不能當分類 ID 用
	_, err = f.propose(fmt.Sprintf(`[{"op":"food_create","ref":"noodle","food":%s},{"op":"category_rename","id":"ref:noodle","name":"x"}]`, noodleJSON))
	wantApp(t, err, "invalid", "ops[1].id")
	// food 格式錯誤帶欄位路徑
	_, err = f.propose(`[{"op":"food_create","food":{"kind":"packaged","bogus":1}}]`)
	wantApp(t, err, "invalid", "ops[0].food")
	// 缺 food
	_, err = f.propose(`[{"op":"food_create"}]`)
	wantApp(t, err, "invalid", "ops[0].food")
	// 食材不存在：套用時才驗證
	_, err = f.propose(fmt.Sprintf(`[{"op":"food_create","food":{"kind":"recipe","name":"麵","base_amount":"1","base_unit":"碗","source":"user","ingredients":[{"food_id":%q,"quantity":"1","unit":"g"}]}}]`, uuid.New()))
	wantApp(t, err, "invalid", "ops[0].food.ingredients[0].food_id")
}

func TestSettings_FoodUpdateFromLookupKeepsSource(t *testing.T) {
	f := setup(t)
	fs := &diet.FoodService{Pool: f.pool}
	nd, err := fs.Create(f.ctx, f.uid, diet.FoodInput{Kind: "packaged", Name: "麵線", BaseAmount: decimal.NewFromInt(100), BaseUnit: "g", Source: "label"})
	testdb.Require(t, err == nil, "create: %v", err)
	upd := strings.Replace(noodleJSON, `"source":"label"`, `"source":"official"`, 1)

	ev := f.mustPropose(fmt.Sprintf(`[{"op":"food_update","id":%q,"from_lookup":true,"food":%s}]`, nd.ID, upd))
	c := contentOf(t, ev)
	testdb.Require(t, c.Names[nd.ID.String()] == "麵線", "draft names: %+v", c.Names)
	f.mustConfirm(ev.ID)
	got, _ := fs.Get(f.ctx, f.uid, nd.ID)
	testdb.Require(t, got.Source == "official" && got.Nutrients.Energy.Equal(decimal.NewFromInt(350)), "lookup: %+v", got)

	ev = f.mustPropose(fmt.Sprintf(`[{"op":"food_update","id":%q,"food":%s}]`, nd.ID, upd))
	f.mustConfirm(ev.ID)
	got, _ = fs.Get(f.ctx, f.uid, nd.ID)
	testdb.Require(t, got.Source == "user", "without from_lookup: %+v", got)
}

func TestSettings_FoodArchive(t *testing.T) {
	f := setup(t)
	fs := &diet.FoodService{Pool: f.pool}
	nd, _ := fs.Create(f.ctx, f.uid, diet.FoodInput{Kind: "packaged", Name: "麵線", BaseAmount: decimal.NewFromInt(100), BaseUnit: "g", Source: "label"})
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"food_archive","id":%q}]`, nd.ID))
	testdb.Require(t, contentOf(t, ev).Names[nd.ID.String()] == "麵線", "names")
	f.mustConfirm(ev.ID)
	got, _ := fs.Get(f.ctx, f.uid, nd.ID)
	testdb.Require(t, got.Status == "archived", "archived: %+v", got)
	_, err := f.propose(fmt.Sprintf(`[{"op":"food_archive","id":%q}]`, uuid.New()))
	wantApp(t, err, "invalid", "ops[0].id")
	_, err = f.propose(`[{"op":"food_archive","id":"ref:x"}]`)
	wantApp(t, err, "invalid", "ops[0].id")
}
