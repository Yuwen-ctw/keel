package tools

import (
	"fmt"
	"strings"

	"keel/internal/diet"
	"keel/internal/finance"
	"keel/internal/platform/inputdef"
	"keel/internal/platform/limits"
	"keel/internal/settingsdraft"
)

// 工具說明中的欄位段落由輸入格式定義產生（inputdef.Def.Describe）；
// 不屬於單一欄位的規則（上限、ref 代稱、整體注意事項）寫在這裡的前言與附註。

// indentLines 在每一行前面加上 prefix。
func indentLines(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

// describeSection 產生「名稱（中文名）：」接縮排的欄位說明。
func describeSection(name string, d *inputdef.Def) string {
	return name + "（" + d.Desc + "）：\n" + indentLines(d.Describe(), "  ")
}

// financeLineKeys 是 create_draft 的 finance 可用的陣列欄位（修改項目 amendments 只用於修改提案）。
var financeLineKeys = []string{"expenses", "incomes", "budget_entries", "transfers", "balances", "trades"}

// financeShape 是記帳草稿 finance 內容的格式說明，create_draft 使用。
var financeShape = func() string {
	parts := make([]string, len(financeLineKeys))
	for i, k := range financeLineKeys {
		parts[i] = describeSection(k, finance.LineDefs[k])
	}
	return "財務明細（物件），只能包含這些陣列欄位，每個陣列的元素欄位如下：\n" + strings.Join(parts, "\n") +
		"\n金額請用十進位字串（例如 \"350\"），ID 欄位填代號（例如分類 c3、帳戶 a2）；不得有其他欄位"
}()

// amendmentShape 是修改提案 amendments 每一項的格式說明，propose_amendment 使用。
var amendmentShape = "amendments 每項：\n" + indentLines(finance.LineDefs["amendments"].Describe(), "  ")

// mealAmendFields 是修改提案中飲食紀錄 set 可用的欄位（白名單）。
var mealAmendFields = strings.Join(diet.AmendableFieldNames(), "、")

// mealShape 是飲食草稿內容的格式說明，create_meal_draft 與 replace_draft 共用。
var mealShape = "entries 每筆：\n" + indentLines(diet.MealEntryDef.Describe(), "  ") +
	"\nnew_foods 每項：\n" + indentLines(diet.NewFoodDef.Describe(), "  ") +
	"\nfood_id 填食品代號（例如 f21）"

// settingsShape 是設定變更 ops 的格式說明，propose_settings_change 使用。
var settingsShape = func() string {
	parts := make([]string, len(settingsdraft.OpOrder))
	for i, op := range settingsdraft.OpOrder {
		parts[i] = describeSection(op, settingsdraft.OpDefs[op])
	}
	return fmt.Sprintf("ops 為依序套用的變更清單（最多 %d 項，超過請分成多次提案），每項為物件，op 為種類，只能含該種類列出的欄位：\n", limits.SettingsOps) +
		strings.Join(parts, "\n") +
		"\n分類 ID 欄位（parent_id、分類 op 的 id、into、expense_category_id、budget_id）可寫成 ref:<代稱>，指向同一份清單中較前面 category_create 的 ref；" +
		"同一份清單內，被改名、合併、封存的分類，後面的 op 仍要照該操作後的狀態成立。"
}()

// componentShape 是飲食紀錄拆解明細每一項的欄位說明（修改提案的 set.components 使用）。
var componentShape = indentLines(diet.ComponentDef.Describe(), "  ")

// batchShape 是批次修改 changes 的格式說明，由註冊表的定義產生；propose_batch_edit 與 replace_draft 共用。
var batchShape = describeSection("changes", finance.BatchChangesDef) +
	"\nchanges 至少一項；同一個標籤不可同時加上與移除；ID 欄位填分類代號（例如 c12）"

// batchSelectionGuidance 是批次修改選取清單成員的說明，propose_batch_edit 與 replace_draft 共用。
var batchSelectionGuidance = "list 為 find_batch_candidates 建立的清單代號，清單還有未讀的頁時回 invalid，須先以 list 加 page 讀完每一頁。" +
	"selection 為這份清單的成員代號或範圍，以逗號分隔（例如 \"x101-x140, x145, x150-x187\"）；mode=exclude 時為全選後排除 selection，selection 為空字串即全選；選取結果不可為 0 筆。" +
	fmt.Sprintf("草稿含清單的全部明細（最多 %s 筆），沒選的列預設不勾；回傳的 batch 含總筆數 total、勾選筆數 selected 與不能套用的列 unavailable（ref、reason）。", limits.Format(limits.BatchLines))
