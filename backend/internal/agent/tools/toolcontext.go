package tools

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

// ToolContextMaxRunes 是跨回合保留的查詢紀錄的字元（rune）上限；超過的紀錄改成省略行。
const ToolContextMaxRunes = 19000

// omittedNote 接在省略行的參數後面，告訴模型這筆結果存在過但沒有保留。
const omittedNote = "（結果過長已省略）"

// queryTools 是會記錄參數與結果的查詢工具；記錄清單、檢視圖片與所有寫入工具都不記。
var queryTools = map[string]bool{
	"search_records": true, "pivot": true, "get_event": true, "list_events": true,
	"budget_balances": true, "account_balances": true, "investments_summary": true,
	"net_worth": true, "net_worth_change": true, "fx_rate": true,
	"search_meals": true, "nutrition_summary": true, "search_foods": true,
	"search_ingredients": true, "lookup_food_nutrition": true, "find_batch_candidates": true,
}

// contextOmitKeys 是查詢紀錄中不保留的結果欄位：find_batch_candidates 的表格可能遠超過字元上限，
// 清單代號表已保存成員，紀錄只留參數、清單代號、總筆數與頁數。
var contextOmitKeys = map[string][]string{"find_batch_candidates": {"columns", "rows"}}

type queryRecord struct {
	name, args, result string
}

// recordQuery 依完成順序記下一次成功的查詢（參數與結果以 encoding/json 編碼，與模型看到的一致；
// contextOmitKeys 列出的結果欄位不記）。同一步的工具呼叫會平行執行，受 mu 保護。
func (tb *Toolbox) recordQuery(name string, args, result any) {
	if omit := contextOmitKeys[name]; omit != nil {
		if m, ok := result.(map[string]any); ok {
			kept := make(map[string]any, len(m))
			for k, v := range m {
				if !slices.Contains(omit, k) {
					kept[k] = v
				}
			}
			result = kept
		}
	}
	a, err := marshalNoEscape(args)
	if err != nil {
		return
	}
	r, err := marshalNoEscape(result)
	if err != nil {
		return
	}
	tb.mu.Lock()
	tb.queries = append(tb.queries, queryRecord{name: name, args: a, result: r})
	tb.mu.Unlock()
}

// marshalNoEscape 與 json.Marshal 相同，但不把 &、<、> 跳脫成 & 等，讓內容與模型在工具結果看到的一致。
func marshalNoEscape(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// ToolContext 把這次回覆的查詢紀錄序列化成文字，依完成順序、以空行分隔；沒有紀錄時回空字串。
// 總長不超過 ToolContextMaxRunes：放不下的那筆改成只有參數的省略行（不截斷 JSON），
// 連省略行也放不下時就停止。
func (tb *Toolbox) ToolContext() string {
	tb.mu.Lock()
	qs := append([]queryRecord(nil), tb.queries...)
	tb.mu.Unlock()

	var parts []string
	used := 0
	for _, q := range qs {
		sep := 0
		if len(parts) > 0 {
			sep = 2
		}
		full := q.name + " " + q.args + "\n→ " + q.result
		if n := utf8.RuneCountInString(full); used+sep+n <= ToolContextMaxRunes {
			parts = append(parts, full)
			used += sep + n
			continue
		}
		omitted := q.name + " " + q.args + " → " + omittedNote
		n := utf8.RuneCountInString(omitted)
		if used+sep+n > ToolContextMaxRunes {
			break
		}
		parts = append(parts, omitted)
		used += sep + n
	}
	return strings.Join(parts, "\n\n")
}
