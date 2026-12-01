package settingsdraft_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/finance/categories"
	"keel/internal/platform/testdb"
	"keel/internal/settingsdraft"
)

// hasKey 檢查原本值有這個鍵（值可為 nil，代表原本沒有）。
func hasKey(b settingsdraft.OpBefore, k string) bool {
	_, ok := b[k]
	return ok
}

// decEq 比較原本值與預期數字；want 為空字串代表預期 nil。
func decEq(v *string, want string) bool {
	if want == "" {
		return v == nil
	}
	return v != nil && decimal.RequireFromString(*v).Equal(decimal.RequireFromString(want))
}

func (f *fixture) setTarget(nutrient, min, max string) {
	f.t.Helper()
	t := diet.Target{Nutrient: nutrient}
	if min != "" {
		d := decimal.RequireFromString(min)
		t.Min = &d
	}
	if max != "" {
		d := decimal.RequireFromString(max)
		t.Max = &d
	}
	testdb.Require(f.t, (&diet.TargetService{Pool: f.pool}).Set(f.ctx, f.uid, t) == nil, "set target")
}

func (f *fixture) reload(ev events.Event) settingsdraft.Content {
	f.t.Helper()
	got, err := f.ev.Get(f.ctx, f.uid, ev.ID)
	testdb.Require(f.t, err == nil, "get: %v", err)
	return contentOf(f.t, got)
}

// 營養門檻：草稿依目前資料附上原本的下限與上限（原本沒有時鍵存在、值為 null）；
// 確認後保留確認當下的原本值，之後門檻再改也不變。
func TestBefore_NutrientTarget(t *testing.T) {
	f := setup(t)
	f.setTarget("protein", "50", "120")
	ev := f.mustPropose(`[{"op":"nutrient_target_set","nutrient":"protein","min":"60"},{"op":"nutrient_target_set","nutrient":"fat","max":"70"}]`)
	c := contentOf(t, ev)
	testdb.Require(t, decEq(c.Before[0]["min"], "50") && decEq(c.Before[0]["max"], "120"), "protein before: %+v", c.Before)
	testdb.Require(t, hasKey(c.Before[1], "min") && hasKey(c.Before[1], "max") && c.Before[1]["min"] == nil && c.Before[1]["max"] == nil, "fat before: %+v", c.Before)
	f.mustConfirm(ev.ID)
	f.setTarget("protein", "10", "")
	c = f.reload(ev)
	testdb.Require(t, decEq(c.Before[0]["min"], "50") && decEq(c.Before[0]["max"], "120"), "confirmed keeps before: %+v", c.Before)
}

// 同一份草稿對同一營養素兩個 op：草稿各自依目前資料；確認後第二個的原本值是第一個套用後的值。
func TestBefore_NutrientTargetSequentialOnConfirm(t *testing.T) {
	f := setup(t)
	ev := f.mustPropose(`[{"op":"nutrient_target_set","nutrient":"protein","min":"60"},{"op":"nutrient_target_set","nutrient":"protein","min":"70"}]`)
	c := contentOf(t, ev)
	testdb.Require(t, decEq(c.Before[0]["min"], "") && decEq(c.Before[1]["min"], ""), "draft before: %+v", c.Before)
	f.mustConfirm(ev.ID)
	c = f.reload(ev)
	testdb.Require(t, decEq(c.Before[0]["min"], "") && decEq(c.Before[1]["min"], "60"), "confirmed before: %+v", c.Before)
}

// 預算規則：原本值為生效日適用的預算（含上層分類繼承的規則），名稱放進 names；
// 沒有規則、或消費類型為同草稿新建的 ref: 分類時，鍵存在、值為 null。
func TestBefore_BudgetRule(t *testing.T) {
	f := setup(t)
	living := f.category(categories.KindBudget, "生活費")
	eatOut := f.category(categories.KindBudget, "外食")
	food := f.category(categories.KindExpense, "餐飲")
	bf, err := f.cat.Create(f.ctx, f.uid, categories.CreateInput{Kind: categories.KindExpense, Name: "早餐", ParentID: &food.ID})
	testdb.Require(t, err == nil, "create child: %v", err)
	other := f.category(categories.KindExpense, "交通")
	_, err = f.rules.Create(f.ctx, f.uid, food.ID, living.ID, "2026-11-01")
	testdb.Require(t, err == nil, "rule: %v", err)

	ev := f.mustPropose(fmt.Sprintf(`[{"op":"budget_rule_create","expense_category_id":%q,"budget_id":%q,"effective_from":"2026-12-01"},`+
		`{"op":"budget_rule_create","expense_category_id":%q,"budget_id":%q,"effective_from":"2026-12-01"},`+
		`{"op":"category_create","ref":"n1","kind":"expense","name":"宵夜"},`+
		`{"op":"budget_rule_create","expense_category_id":"ref:n1","budget_id":%q,"effective_from":"2026-12-01"},`+
		`{"op":"category_create","ref":"n2","kind":"expense","name":"午餐","parent_id":%q},`+
		`{"op":"budget_rule_create","expense_category_id":"ref:n2","budget_id":%q,"effective_from":"2026-12-01"}]`,
		bf.ID, eatOut.ID, other.ID, eatOut.ID, eatOut.ID, food.ID, eatOut.ID))
	check := func(c settingsdraft.Content, when string) {
		t.Helper()
		// 同草稿新建、上層有規則的分類：原本會繼承上層的預算
		b5 := c.Before[5]["budget_id"]
		testdb.Require(t, b5 != nil && *b5 == living.ID.String(), "%s ref with parent: %+v", when, c.Before)
		b0 := c.Before[0]["budget_id"]
		testdb.Require(t, b0 != nil && *b0 == living.ID.String() && c.Names[living.ID.String()] == "生活費", "%s inherited: %+v names %+v", when, c.Before, c.Names)
		testdb.Require(t, hasKey(c.Before[1], "budget_id") && c.Before[1]["budget_id"] == nil, "%s no rule: %+v", when, c.Before)
		testdb.Require(t, !hasKey(c.Before[2], "budget_id") && hasKey(c.Before[3], "budget_id") && c.Before[3]["budget_id"] == nil, "%s ref: %+v", when, c.Before)
	}
	check(contentOf(t, ev), "draft")
	f.mustConfirm(ev.ID)
	check(f.reload(ev), "confirmed")
}

// 格式錯誤的預算規則：計算原本值不搶先查詢，錯誤仍是原本的欄位錯誤（不是 SQL 錯誤）。
func TestBefore_MalformedRuleKeepsFieldError(t *testing.T) {
	f := setup(t)
	b := f.category(categories.KindBudget, "生活費")
	e := f.category(categories.KindExpense, "餐飲")
	_, err := f.propose(fmt.Sprintf(`[{"op":"budget_rule_create","expense_category_id":%q,"budget_id":%q,"effective_from":"2026-13-01"}]`, e.ID, b.ID))
	wantApp(t, err, "invalid", "ops[0].effective_from")
	_, err = f.propose(fmt.Sprintf(`[{"op":"budget_rule_create","expense_category_id":"not-a-uuid","budget_id":%q,"effective_from":"2026-12-01"}]`, b.ID))
	wantApp(t, err, "invalid", "ops[0].expense_category_id")
}

// 舊的確認紀錄（加入原本值之前確認的）沒有 before，讀取時原樣回傳、不補欄位。
func TestBefore_LegacyConfirmedHasNoBefore(t *testing.T) {
	f := setup(t)
	ev := f.mustPropose(`[{"op":"nutrient_target_set","nutrient":"protein","min":"60"}]`)
	f.mustConfirm(ev.ID)
	su := testdb.Superuser(t, f.pool)
	_, err := su.Exec(f.ctx, `SET session_replication_role = replica`)
	testdb.Require(t, err == nil, "replica: %v", err)
	_, err = su.Exec(f.ctx, `UPDATE core.events SET content = $2 WHERE id = $1`, ev.ID,
		`{"ops":[{"op":"nutrient_target_set","nutrient":"protein","min":"60"}],"names":{},"refs":{},"applied":true}`)
	testdb.Require(t, err == nil, "legacy content: %v", err)
	got, err := f.ev.Get(f.ctx, f.uid, ev.ID)
	testdb.Require(t, err == nil, "get: %v", err)
	raw := string(got.Payload[settingsdraft.ModuleName])
	testdb.Require(t, !strings.Contains(raw, `"before"`), "legacy must not gain before: %s", raw)
}

// 卡片逐項修改後重新讀取：原本值依新的 op 重算。
func TestBefore_RecomputedAfterOpEdit(t *testing.T) {
	f := setup(t)
	f.setTarget("protein", "50", "")
	ev := f.mustPropose(`[{"op":"nutrient_target_set","nutrient":"protein","min":"60"}]`)
	testdb.Require(t, decEq(contentOf(t, ev).Before[0]["min"], "50"), "before edit")
	got, err := f.ev.ReplaceDraft(f.ctx, f.uid, ev.ID, events.CreateInput{
		Kind: settingsdraft.Kind, OccurredOn: "2026-11-27",
		Payload: map[string]json.RawMessage{settingsdraft.ModuleName: json.RawMessage(`{"ops":[{"op":"nutrient_target_set","nutrient":"fat","min":"10"}]}`)},
	})
	testdb.Require(t, err == nil, "replace: %v", err)
	c := contentOf(t, got)
	testdb.Require(t, hasKey(c.Before[0], "min") && c.Before[0]["min"] == nil, "after edit: %+v", c.Before)
}

// 其他 op 沒有原本值。
func TestBefore_OtherOpsAbsent(t *testing.T) {
	f := setup(t)
	a := f.category(categories.KindExpense, "餐飲")
	ev := f.mustPropose(fmt.Sprintf(`[{"op":"category_rename","id":%q,"name":"飲食"}]`, a.ID))
	_, ok := contentOf(t, ev).Before[0]
	testdb.Require(t, !ok, "rename has no before")
}
