package tools_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/genai"

	"keel/internal/diet"
	"keel/internal/platform/limits"
	"keel/internal/platform/testdb"
)

func toolDescriptions(t *testing.T) map[string]string {
	t.Helper()
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	desc := map[string]string{}
	for _, tl := range ts {
		desc[tl.Name()] = tl.Description()
	}
	return desc
}

// 工具說明的欄位段落由輸入格式定義產生：不再寫「格式同另一個工具」，規則與上限數字齊全。
func TestToolDescriptionsGenerated(t *testing.T) {
	desc := toolDescriptions(t)

	s := desc["propose_settings_change"]
	testdb.Require(t, !strings.Contains(s, "格式同"), "propose_settings_change 不應寫「格式同」：%s", s)
	testdb.Require(t, strings.Contains(s, "looked_up_at"), "propose_settings_change 缺 looked_up_at：%s", s)
	for _, v := range []string{"label", "web", "estimate", "user"} {
		testdb.Require(t, strings.Contains(s, v), "propose_settings_change 缺 source 值 %s", v)
	}
	testdb.Require(t, strings.Contains(s, fmt.Sprintf("最多 %d 項", limits.SettingsOps)), "propose_settings_change 缺上限：%s", s)
	// 逐項規則
	for _, w := range []string{
		"category_create", "category_rename", "category_merge", "category_archive", "budget_rule_create", "nutrient_target_set",
		"food_create", "food_update", "food_archive", "from_lookup",
		"預設 TWD，子預算沿用上層、不可另給", "effective_from", "YYYY-MM-DD",
		"ref:<較前面 food_create 的 ref>", "ingredients",
		"ref:<代稱>", "較前面 category_create 的 ref", "被改名、合併、封存的分類，後面的 op 仍要照該操作後的狀態成立",
	} {
		testdb.Require(t, strings.Contains(s, w), "propose_settings_change 缺少 %q：%s", w, s)
	}

	m := desc["create_meal_draft"]
	for _, k := range diet.NutrientKeys {
		testdb.Require(t, strings.Contains(m, k), "create_meal_draft 缺營養鍵 %s：%s", k, m)
	}
	for _, w := range []string{"eaten_at", "meal_tag", "food_ref", "new_foods", "ref:<new_foods 的 ref>", "looked_up_at", "units",
		"只有兩種寫法", "不要再給 name、nutrients、source", "沒有 food_id 就一定要給 nutrients", "表示幾份", "breakdown", "數值一律字串"} {
		testdb.Require(t, strings.Contains(m, w), "create_meal_draft 缺少 %q：%s", w, m)
	}

	c := desc["create_draft"]
	for _, w := range []string{"expenses", "incomes", "budget_entries", "transfers", "balances", "trades",
		"budget_override_id", "basket_account_id", "from_account_id", "amount_to", "fx_rate", "delta", "asset_class", "symbol",
		"配息收入一律台幣", "只限現金帳戶", "十進位字串", "ID 欄位填代號（例如分類 c3、帳戶 a2）", "不得有其他欄位"} {
		testdb.Require(t, strings.Contains(c, w), "create_draft 缺少 %q：%s", w, c)
	}
	testdb.Require(t, !strings.Contains(c, "amendments"), "create_draft 不含修改項目：%s", c)

	a := desc["propose_amendment"]
	for _, w := range []string{"target_id", "expense_line", "balance_snapshot", "meal_entry", "eaten_at、meal_tag、name、food_id、quantity、unit、nutrients、note、components", "set.food_id 換成另一個食品"} {
		testdb.Require(t, strings.Contains(a, w), "propose_amendment 缺少 %q：%s", w, a)
	}
}

// 所有工具說明與參數說明（jsonschema）都不依賴「格式同另一個工具」。
func TestNoToolSaysSameFormatAs(t *testing.T) {
	f := setup(t)
	ts, err := f.tb.ADKTools()
	testdb.Require(t, err == nil, "ADKTools: %v", err)
	for _, tl := range ts {
		testdb.Require(t, !strings.Contains(tl.Description(), "格式同"), "%s 說明含「格式同」", tl.Name())
		d, ok := tl.(interface {
			Declaration() *genai.FunctionDeclaration
		})
		if !ok {
			t.Fatalf("%s 沒有實作 Declaration()，無法檢查參數說明", tl.Name())
		}
		b, err := json.Marshal(d.Declaration())
		if err != nil {
			t.Fatalf("%s 的 Declaration 無法序列化：%v", tl.Name(), err)
		}
		testdb.Require(t, !strings.Contains(string(b), "格式同"), "%s 參數說明含「格式同」：%s", tl.Name(), b)
	}
}

// 修改提案與取代草稿的欄位段落都由定義產生；飲食新食物不含只用於組合的 ingredients。
func TestGeneratedSectionsEmbedded(t *testing.T) {
	desc := toolDescriptions(t)
	a := desc["propose_amendment"]
	for _, w := range []string{"meal_entry", "components 每項欄位", "只在修改已入帳紀錄時用來對應目前的明細"} {
		testdb.Require(t, strings.Contains(a, w), "propose_amendment 缺少 %q：%s", w, a)
	}
	// 唯讀欄位不列在說明中
	testdb.Require(t, !strings.Contains(a, "food_name（"), "唯讀欄位 food_name 不應列出：%s", a)
	r := desc["replace_draft"]
	for _, w := range []string{"entries 每筆", "new_foods 每項", "expenses（支出）", "category_create（新增分類）", "food_id 填食品代號（例如 f21）"} {
		testdb.Require(t, strings.Contains(r, w), "replace_draft 缺少 %q", w)
	}
	m := desc["create_meal_draft"]
	testdb.Require(t, !strings.Contains(m[strings.Index(m, "new_foods 每項"):], "ingredients"), "new_foods 不應列 ingredients：%s", m)
	testdb.Require(t, strings.Contains(m, "food_id 填食品代號（例如 f21）"), "create_meal_draft 缺 ID 附註")
}
