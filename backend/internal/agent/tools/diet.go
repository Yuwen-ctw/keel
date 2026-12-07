package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"keel/internal/analytics/nutrition"
	"keel/internal/chat"
	"keel/internal/core/events"
	"keel/internal/diet"
	"keel/internal/platform/apperr"
	"keel/internal/platform/clock"
)

// 飲食工具：查食品資料庫與衛福部食品、上網查連鎖店與包裝食品營養、建立飲食草稿、查飲食紀錄與營養彙總。
// 與財務工具相同，只能建立草稿，不能直接寫入食品資料庫或已入帳的紀錄。

// NutritionLookup 上網查詢連鎖店、店家與包裝食品的營養成分（另外呼叫一次模型並開啟 Google 搜尋，多個品項一次查）。
type NutritionLookup interface {
	// 回傳的 LookupBatch 與 items 同序同長度；LLMCall 是這次模型呼叫的用量（沒呼叫模型時為 nil），由工具箱收集後連到回覆。
	Lookup(ctx context.Context, uid, convID uuid.UUID, items []LookupItem) (LookupBatch, *chat.LLMCall, error)
}

// LookupResult 是一個品項的查詢結果；Found 為 false 時 Food 為 nil，由模型改以推估。
// Food.Source 一律為 web（網路查詢）。
type LookupResult struct {
	Found bool            `json:"found"`
	Food  *diet.FoodInput `json:"food,omitempty"`
	Note  string          `json:"note,omitempty"`
}

// mealShape 是飲食草稿內容的格式說明，create_meal_draft 與 replace_draft 共用。
const mealShape = "entries 每筆：eaten_at（如 2026-11-26T12:30:00+08:00，省略為現在）、meal_tag=breakfast|lunch|dinner|snack、name、" +
	"food_id 或 food_ref=ref:<new_foods 的 ref>（引用時須給 quantity、unit，營養由程式換算）、否則直接給 nutrients、source=label|web|estimate|user、note。" +
	"components 每項只有兩種寫法：(1) 引用食品：food_id（UUID，我的或衛福部食品，衛福部用 g）+ quantity + unit，不要再給 name、nutrients、source；(2) 獨立食材：name + quantity + unit + nutrients + source（estimate|label|web|user，一般估算填 estimate；tfda 只限引用衛福部食品）。" +
	"沒有 food_id 就一定要給 nutrients（9 個鍵的字串數值）與 name。有 components 時該筆不給 food_id、food_ref、nutrients、source（程式設為 breakdown），quantity、unit 仍可給，表示幾份（例如 1 盤），可省略。" +
	"new_foods 每項：ref、save、food（kind=food、name、brand、base_amount、base_unit、nutrients、source、looked_up_at（照抄查詢結果）、units=[{name, amount（等於多少 base_unit）}]）。" +
	"nutrients 鍵：energy（kcal）、protein、fat、saturated_fat、trans_fat、carbohydrate、sugar、sodium（mg）、fiber，未知為 0。數值一律字串。"

// SearchFoodsArgs 是 search_foods 的參數。
type SearchFoodsArgs struct {
	Q     string `json:"q" jsonschema:"名稱或品牌關鍵字；空字串列出全部"`
	Limit int    `json:"limit,omitempty" jsonschema:"最多幾筆，預設 20"`
}

// FoodsResult 是 search_foods 的結果。
type FoodsResult struct {
	Foods []diet.Food `json:"foods"`
}

// SearchFoods 依名稱或品牌搜尋使用中的食物（含換算單位、每基準量營養、組合的食材名稱）。
func (tb *Toolbox) SearchFoods(ctx context.Context, args SearchFoodsArgs) (FoodsResult, error) {
	foods, err := tb.Foods.Search(ctx, tb.UserID, args.Q, args.Limit, "mine")
	if err != nil {
		return FoodsResult{}, appErr(err)
	}
	return FoodsResult{Foods: foods}, nil
}

// 一次食材查詢的上限，與每個查詢最多回傳的筆數（自己的食品、衛福部食品各自計算）。
const (
	maxSearchIngredientQueries = 15
	maxOwnIngredientMatches    = 3
	maxTFDAMatches             = 5
)

// SearchIngredientsArgs 是 search_ingredients 的參數。
type SearchIngredientsArgs struct {
	Queries []string `json:"queries" jsonschema:"食材名稱，1～15 個；同一則訊息的食材一次查"`
}

// IngredientMatch 是一筆食材查詢結果；營養為每基準量（衛福部食品為每 100 g）。
type IngredientMatch struct {
	FoodID      uuid.UUID      `json:"food_id"`
	Owner       string         `json:"owner"` // me 或 tfda
	Name        string         `json:"name"`
	Brand       string         `json:"brand,omitempty"`
	Aliases     string         `json:"aliases,omitempty"`
	Category    string         `json:"category,omitempty"`
	Description string         `json:"description,omitempty"`
	BaseAmount  string         `json:"base_amount"` // 衛福部為 "100"
	BaseUnit    string         `json:"base_unit"`   // 衛福部為 "g"
	Units       []diet.Unit    `json:"units,omitempty"`
	Nutrients   diet.Nutrients `json:"nutrients"` // 每基準量
}

// IngredientQueryResult 是一個查詢的結果，自己的食品在前。
type IngredientQueryResult struct {
	Query string            `json:"query"`
	Foods []IngredientMatch `json:"foods"`
}

// SearchIngredientsResult 是 search_ingredients 的結果，Results 與 queries 同序。
type SearchIngredientsResult struct {
	Results []IngredientQueryResult `json:"results"`
}

// SearchIngredients 查使用者自己的食品（最多 3 筆）與衛福部食品（最多 5 筆），依查詢分組，自己的在前；不呼叫模型、不上網。
func (tb *Toolbox) SearchIngredients(ctx context.Context, args SearchIngredientsArgs) (SearchIngredientsResult, error) {
	if len(args.Queries) == 0 || len(args.Queries) > maxSearchIngredientQueries {
		return SearchIngredientsResult{}, apperr.Invalid("queries", "查詢需為 1～15 個")
	}
	qs := make([]string, len(args.Queries))
	for i, q := range args.Queries {
		if qs[i] = strings.TrimSpace(q); qs[i] == "" {
			return SearchIngredientsResult{}, apperr.Invalid(fmt.Sprintf("queries[%d]", i), "請提供食材名稱")
		}
	}
	out := SearchIngredientsResult{Results: make([]IngredientQueryResult, 0, len(qs))}
	for _, q := range qs {
		r := IngredientQueryResult{Query: q, Foods: []IngredientMatch{}}
		for _, s := range []struct {
			scope, owner string
			limit        int
		}{{"mine", "me", maxOwnIngredientMatches}, {"tfda", "tfda", maxTFDAMatches}} {
			foods, err := tb.Foods.Search(ctx, tb.UserID, q, s.limit, s.scope)
			if err != nil {
				return SearchIngredientsResult{}, appErr(err)
			}
			for _, f := range foods {
				r.Foods = append(r.Foods, IngredientMatch{FoodID: f.ID, Owner: s.owner, Name: f.Name, Brand: f.Brand, Aliases: f.Aliases,
					Category: f.Category, Description: f.Description, BaseAmount: f.BaseAmount.String(), BaseUnit: f.BaseUnit,
					Units: f.Units, Nutrients: f.Nutrients})
			}
		}
		out.Results = append(out.Results, r)
	}
	return out, nil
}

// maxLookupItems 是一次營養查詢的品項上限。
const maxLookupItems = 8

// maxLookupQueryRunes 是營養查詢品名的字數上限（以 rune 計）；品名會送到網路搜尋，限制長度避免夾帶其他資料。
const maxLookupQueryRunes = 50

// LookupItem 是要查營養的一個品項。
type LookupItem struct {
	Query string `json:"query" jsonschema:"品名，最多 50 字；包裝食品含品牌，例如 統一肉燥麵、牛肉麵"`
	Kind  string `json:"kind" jsonschema:"packaged（包裝食品）、dish（連鎖店或店家品項）或 generic（一般食物，只在使用者明確要求上網查時使用）"`
}

// LookupFoodArgs 是 lookup_food_nutrition 的參數。
type LookupFoodArgs struct {
	Items []LookupItem `json:"items" jsonschema:"要查的品項，1～8 個；同一則訊息的品項一次查"`
}

// LookupBatch 是一次營養查詢的結果，Results 與輸入的品項同序同長度。
type LookupBatch struct {
	Results []LookupResult `json:"results"`
}

// LookupFoodNutrition 上網查連鎖店、店家與包裝食品（使用者明確要求時也查一般食物）的營養（多個品項一次查）；查不到的品項 found=false。
func (tb *Toolbox) LookupFoodNutrition(ctx context.Context, args LookupFoodArgs) (LookupBatch, error) {
	if len(args.Items) == 0 || len(args.Items) > maxLookupItems {
		return LookupBatch{}, apperr.Invalid("items", "品項需為 1～8 個")
	}
	items := make([]LookupItem, len(args.Items))
	for i, it := range args.Items {
		q := strings.TrimSpace(it.Query)
		if q == "" {
			return LookupBatch{}, apperr.Invalid(fmt.Sprintf("items[%d].query", i), "請提供品名")
		}
		if utf8.RuneCountInString(q) > maxLookupQueryRunes {
			return LookupBatch{}, apperr.Invalid(fmt.Sprintf("items[%d].query", i), "品名最多 50 個字，只放食品名稱與品牌")
		}
		if strings.IndexFunc(q, unicode.IsControl) >= 0 {
			return LookupBatch{}, apperr.Invalid(fmt.Sprintf("items[%d].query", i), "品名只能是單行的食品名稱")
		}
		if it.Kind != "packaged" && it.Kind != "dish" && it.Kind != "generic" {
			return LookupBatch{}, apperr.Invalid(fmt.Sprintf("items[%d].kind", i), "kind 只能是 packaged、dish 或 generic")
		}
		items[i] = LookupItem{Query: q, Kind: it.Kind}
	}
	if tb.Lookup == nil {
		return LookupBatch{}, &apperr.Error{Code: "internal", Message: "營養查詢未設定，請改以推估", Cause: errors.New("tools: Lookup 未設定")}
	}
	res, call, err := tb.Lookup.Lookup(ctx, tb.UserID, tb.ConversationID, items)
	if call != nil {
		tb.mu.Lock()
		tb.sideCalls = append(tb.sideCalls, *call)
		tb.mu.Unlock()
	}
	if err != nil {
		return LookupBatch{}, appErr(err)
	}
	return res, nil
}

// MealDraftArgs 是 create_meal_draft 的參數。
type MealDraftArgs struct {
	Note     string           `json:"note,omitempty" jsonschema:"事件備註，最多 500 字"`
	Entries  []map[string]any `json:"entries" jsonschema:"飲食紀錄，至少一筆，格式見工具描述"`
	NewFoods []map[string]any `json:"new_foods,omitempty" jsonschema:"食品資料庫沒有、要新增的食物，格式見工具描述"`
}

func (tb *Toolbox) now() time.Time {
	if tb.Now != nil {
		return tb.Now()
	}
	return time.Now()
}

// mealInput 組出飲食草稿：沒給 eaten_at 的紀錄填入現在時間（台北），occurred_on 為第一筆 eaten_at 的台北日期。
// 數值經 decimalStrings 檢查；其餘格式由飲食模組驗證。
// prev 是替換前同一草稿中拆解紀錄的營養加總（以紀錄 id 對應），建立草稿時為 nil。
func (tb *Toolbox) mealInput(note string, entries, newFoods []map[string]any, prev map[string]diet.Nutrients) (events.CreateInput, error) {
	if len(entries) == 0 {
		return events.CreateInput{}, apperr.Invalid("entries", "至少需要一筆飲食紀錄")
	}
	now := tb.now().In(clock.Taipei()).Format(time.RFC3339)
	list := make([]any, len(entries))
	for i, e := range entries {
		c := make(map[string]any, len(e)+1)
		for k, v := range e {
			c[k] = v
		}
		unquoteKeys(c)
		if s, _ := c["eaten_at"].(string); strings.TrimSpace(s) == "" {
			c["eaten_at"] = now
		}
		list[i] = c
	}
	first, _ := list[0].(map[string]any)["eaten_at"].(string)
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(first))
	if err != nil {
		return events.CreateInput{}, apperr.Invalid("entries[0].eaten_at", "用餐時間格式例如 2026-11-26T12:30:00+08:00")
	}
	foods := make([]any, len(newFoods))
	normalized := make([]map[string]any, len(newFoods))
	for i, f := range newFoods {
		normalized[i] = normalizeNewFood(f)
		if food, ok := normalized[i]["food"].(map[string]any); ok {
			diet.FoodDefAt(tb.now()).Apply(food, true)
		}
		foods[i] = normalized[i]
	}
	normalizeEntryRefs(list, normalized)
	normalizeComponents(list)
	dropStaleSums(list, prev)
	clean, err := decimalStrings("diet", map[string]any{"entries": list, "new_foods": foods})
	if err != nil {
		return events.CreateInput{}, err
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return events.CreateInput{}, apperr.Invalid("entries", "飲食內容無法轉成 JSON，請檢查欄位值是否為字串、數字或物件："+err.Error())
	}
	return events.CreateInput{Kind: diet.KindMeal, OccurredOn: clock.TodayTaipei(t), Note: note, Source: tb.source(),
		Payload: map[string]json.RawMessage{diet.ModuleName: raw}}, nil
}

// normalizeNewFood 修正模型常見但無害的新食物寫法：外層食物欄位併入 food（food 內已有的優先）、
// 與基準單位或前一個單位「同名且數量相同」的換算單位略過、沒給 source 時視為推估。
// 名稱相同但數量衝突的單位保留，交給飲食模組回報 invalid。food 存在但不是物件時原樣保留。
func normalizeNewFood(nf map[string]any) map[string]any {
	out := make(map[string]any, len(nf))
	f := map[string]any{}
	if raw, present := nf["food"]; present {
		food, ok := raw.(map[string]any)
		if !ok {
			for k, v := range nf {
				out[k] = v
			}
			return out
		}
		for k, v := range food {
			f[k] = v
		}
	}
	for k, v := range nf {
		switch k {
		case "ref", "save", "food":
			out[k] = v
		default:
			if _, has := f[k]; !has {
				f[k] = v
			}
		}
	}
	if _, ok := out["food"]; !ok && len(f) == 0 {
		return out
	}
	if s, _ := f["source"].(string); strings.TrimSpace(s) == "" {
		f["source"] = "estimate"
	}
	if units, ok := f["units"].([]any); ok {
		base, _ := f["base_unit"].(string)
		amounts := map[string]any{}
		if a, ok := f["base_amount"]; ok {
			amounts[strings.TrimSpace(base)] = a
		}
		kept := make([]any, 0, len(units))
		for _, u := range units {
			m, ok := u.(map[string]any)
			name, _ := m["name"].(string)
			name = strings.TrimSpace(name)
			if ok && name != "" {
				prev, seen := amounts[name]
				if seen && sameAmount(prev, m["amount"]) {
					continue
				}
				if !seen {
					amounts[name] = m["amount"]
				}
			}
			kept = append(kept, u)
		}
		f["units"] = kept
	}
	out["food"] = f
	return out
}

// sameAmount 判斷兩個數量（字串或數字）是否為相同的數值；任一方無法解析視為不同。
func sameAmount(a, b any) bool {
	da, err1 := decimal.NewFromString(strings.TrimSpace(fmt.Sprint(a)))
	db, err2 := decimal.NewFromString(strings.TrimSpace(fmt.Sprint(b)))
	return err1 == nil && err2 == nil && da.Equal(db)
}

// nameMatches 名稱為空、相同或互相包含（去空白、不分大小寫）。
func nameMatches(entry, food string) bool {
	e, f := strings.ToLower(strings.TrimSpace(entry)), strings.ToLower(strings.TrimSpace(food))
	return e == "" || e == f || (f != "" && (strings.Contains(e, f) || strings.Contains(f, e)))
}

// normalizeEntryRefs 就地修正紀錄：food_ref 少了 ref: 前綴但對得上 new_foods 的 ref 時補上；
// 只有一個新食物、紀錄有份量與單位、沒有營養與食物引用、名稱對得上該食物時，視為引用它；
// 沒引用食物、沒給 source 卻直接給營養的紀錄，來源視為推估。
func normalizeEntryRefs(entries []any, newFoods []map[string]any) {
	refs := map[string]bool{}
	for _, nf := range newFoods {
		if r, _ := nf["ref"].(string); strings.TrimSpace(r) != "" {
			refs[strings.TrimSpace(r)] = true
		}
	}
	for _, e := range entries {
		m, _ := e.(map[string]any)
		if m == nil {
			continue
		}
		ref, _ := m["food_ref"].(string)
		ref = strings.TrimSpace(ref)
		if ref != "" && !strings.HasPrefix(ref, "ref:") && refs[ref] {
			m["food_ref"] = "ref:" + ref
		}
		if ref == "" && m["food_id"] == nil && m["nutrients"] == nil && len(newFoods) == 1 && m["quantity"] != nil && m["unit"] != nil {
			r, _ := newFoods[0]["ref"].(string)
			food, _ := newFoods[0]["food"].(map[string]any)
			fname, _ := food["name"].(string)
			ename, _ := m["name"].(string)
			if strings.TrimSpace(r) != "" && nameMatches(ename, fname) {
				ref = strings.TrimSpace(r)
				m["food_ref"] = "ref:" + ref
			}
		}
		if s, _ := m["source"].(string); strings.TrimSpace(s) == "" && ref == "" && m["food_id"] == nil && m["nutrients"] != nil {
			m["source"] = "estimate"
		}
	}
}

// normalizeComponents 就地修正紀錄與明細常見但無害的寫法：欄位名稱多包一層引號時去掉；
// 有 components 的紀錄不需要的 source=breakdown（程式自己設定）略過；明細的 null 欄位視為沒給；
// 沒有 food_id、有 nutrients 卻沒給 source 的明細，來源視為推估。其餘錯誤交給飲食模組回報。
func normalizeComponents(entries []any) {
	for _, e := range entries {
		m, _ := e.(map[string]any)
		if m == nil {
			continue
		}
		cs, _ := m["components"].([]any)
		if len(cs) == 0 {
			continue
		}
		if s, _ := m["source"].(string); strings.TrimSpace(s) == "breakdown" {
			delete(m, "source")
		}
		// get_event 讀出的拆解紀錄帶 null 的 food_id、food_ref，視為沒給；加總營養由飲食模組比對。
		for _, k := range []string{"nutrients", "food_id", "food_ref"} {
			if v, has := m[k]; has && v == nil {
				delete(m, k)
			}
		}
		out := make([]any, len(cs))
		for i, c := range cs {
			cm, ok := c.(map[string]any)
			if !ok {
				out[i] = c
				continue
			}
			n := make(map[string]any, len(cm)+1)
			for k, v := range cm {
				n[k] = v
			}
			unquoteKeys(n)
			for k, v := range n {
				if v == nil && (k == "nutrients" || k == "food_id" || k == "source") {
					delete(n, k)
				}
			}
			nut, _ := n["nutrients"].(map[string]any)
			if s, _ := n["source"].(string); strings.TrimSpace(s) == "" && n["food_id"] == nil && len(nut) > 0 {
				n["source"] = "estimate"
			}
			out[i] = n
		}
		m["components"] = out
	}
}

// dropStaleSums 略過照抄的舊加總：拆解紀錄帶的營養等於替換前同一筆（同 id）的加總時，
// 代表模型只是把 get_event 讀出的值原樣帶回（可能同時改了明細），由程式重新加總。
// 其他值保留，交給飲食模組比對，與新的加總不同時回報錯誤。
func dropStaleSums(entries []any, prev map[string]diet.Nutrients) {
	if len(prev) == 0 {
		return
	}
	for _, e := range entries {
		m, _ := e.(map[string]any)
		if cs, _ := m["components"].([]any); len(cs) == 0 || m["nutrients"] == nil {
			continue
		}
		id, _ := m["id"].(string)
		old, ok := prev[strings.TrimSpace(id)]
		if !ok {
			continue
		}
		raw, err := json.Marshal(m["nutrients"])
		if err != nil {
			continue
		}
		if n, err := diet.ParseNutrients(raw, "nutrients"); err == nil && n.Equal(old) {
			delete(m, "nutrients")
		}
	}
}

// breakdownSums 取出飲食草稿中各拆解紀錄目前的營養加總（以紀錄 id 對應）。
func breakdownSums(ev events.Event) map[string]diet.Nutrients {
	var c diet.Content
	if json.Unmarshal(ev.Payload[diet.ModuleName], &c) != nil {
		return nil
	}
	out := map[string]diet.Nutrients{}
	for _, e := range c.Entries {
		if len(e.Components) > 0 {
			out[e.ID.String()] = e.Nutrients
		}
	}
	return out
}

// unquoteKeys 把外層多包一層雙引號的欄位名稱還原（例如 "\"name\"" 視為 name）；已有同名欄位時不覆蓋。
func unquoteKeys(m map[string]any) {
	for k, v := range m {
		t := strings.Trim(k, "\"")
		if t == k || t == "" {
			continue
		}
		delete(m, k)
		if _, has := m[t]; !has {
			m[t] = v
		}
	}
}

// CreateMealDraft 建立 kind=meal 的飲食草稿，來源為觸發這次回覆的訊息。
func (tb *Toolbox) CreateMealDraft(ctx context.Context, args MealDraftArgs) (DraftResult, error) {
	in, err := tb.mealInput(args.Note, args.Entries, args.NewFoods, nil)
	if err != nil {
		return DraftResult{}, err
	}
	ev, err := tb.Events.CreateDraft(ctx, tb.UserID, in)
	if err != nil {
		return DraftResult{}, appErr(err)
	}
	tb.show(ev.ID)
	return DraftResult{Event: ev}, nil
}

// SearchMealsArgs 是 search_meals 的參數。
type SearchMealsArgs struct {
	From string `json:"from" jsonschema:"起始日期 YYYY-MM-DD（含）"`
	To   string `json:"to" jsonschema:"結束日期 YYYY-MM-DD（含）"`
	Q    string `json:"q,omitempty" jsonschema:"名稱或備註關鍵字"`
}

// MealsResult 是 search_meals 的結果。
type MealsResult struct {
	Entries []diet.MealEntry `json:"entries"`
}

// SearchMeals 依日期區間與關鍵字列出已入帳的飲食紀錄（不含草稿），依用餐時間排序。
func (tb *Toolbox) SearchMeals(ctx context.Context, args SearchMealsArgs) (MealsResult, error) {
	if args.From == "" || args.To == "" {
		return MealsResult{}, apperr.Invalid("from", "請提供起訖日期")
	}
	es, err := tb.Meals.List(ctx, tb.UserID, diet.MealQuery{From: args.From, To: args.To, Q: strings.TrimSpace(args.Q)})
	if err != nil {
		return MealsResult{}, appErr(err)
	}
	return MealsResult{Entries: es}, nil
}

// NutritionSummaryArgs 是 nutrition_summary 的參數。
type NutritionSummaryArgs struct {
	From   string `json:"from" jsonschema:"起始日期 YYYY-MM-DD（含）"`
	To     string `json:"to" jsonschema:"結束日期 YYYY-MM-DD（含）"`
	Period string `json:"period" jsonschema:"分組：day、week（週一起）或 month"`
}

// NutritionSummary 回傳期間的營養彙總（只計已入帳），原樣轉交 nutrition.Service.Summary。
func (tb *Toolbox) NutritionSummary(ctx context.Context, args NutritionSummaryArgs) (nutrition.Result, error) {
	res, err := tb.Nutrition.Summary(ctx, tb.UserID, nutrition.Query{From: args.From, To: args.To, Period: args.Period})
	if err != nil {
		return nutrition.Result{}, appErr(err)
	}
	return res, nil
}

// msgDietKindSwitch 是替換飲食草稿時內容種類不符的訊息。
const msgDietKindSwitch = "飲食草稿只能以 entries、new_foods 替換；記帳、設定變更與飲食草稿的種類不能互換，請捨棄後重建"

// mealKindAliases 是替換飲食草稿時，模型可能帶的、明確指飲食草稿的 kind 寫法。
var mealKindAliases = map[string]bool{diet.KindMeal: true, "meal_draft": true, "diet": true, "food": true}

// replaceMealInput 組出替換飲食草稿的內容。空的 finance、ops 視為沒帶；
// 帶了實際內容的 finance、ops，或不是飲食的 kind（沒帶 entries 時），才算種類互換，並指出是哪個欄位。
func (tb *Toolbox) replaceMealInput(args ReplaceDraftArgs, cur events.Event) (events.CreateInput, error) {
	if len(args.Finance) > 0 {
		return events.CreateInput{}, apperr.Invalid("finance", "目前草稿是飲食草稿，請拿掉 finance，只帶 entries、new_foods；"+msgDietKindSwitch)
	}
	if len(args.Ops) > 0 {
		return events.CreateInput{}, apperr.Invalid("ops", "目前草稿是飲食草稿，請拿掉 ops，只帶 entries、new_foods；"+msgDietKindSwitch)
	}
	if k := strings.ToLower(strings.TrimSpace(args.Kind)); k != "" && !mealKindAliases[k] && len(args.Entries) == 0 {
		return events.CreateInput{}, apperr.Invalid("kind", "目前草稿是飲食草稿，請拿掉 kind（不能是 "+args.Kind+"），只帶 entries、new_foods；"+msgDietKindSwitch)
	}
	return tb.mealInput(args.Note, args.Entries, args.NewFoods, breakdownSums(cur))
}

// dietAmendments 把 meal_entry 目標組成 payload.diet.amendments（修改提案由飲食模組驗證）。
func dietAmendments(args []AmendmentArg) (json.RawMessage, error) {
	list := make([]map[string]any, 0, len(args))
	for i, a := range args {
		field := fmt.Sprintf("amendments[%d]", i)
		id, err := parseID(field+".target_id", a.TargetID)
		if err != nil {
			return nil, err
		}
		item := map[string]any{"target_id": id}
		switch a.Action {
		case "void":
			item["void"] = true
		case "update":
			set, err := decimalStrings(field+".set", a.Set)
			if err != nil {
				return nil, err
			}
			item["set"] = set
		default:
			return nil, apperr.Invalid(field+".action", "action 只能是 update 或 void")
		}
		list = append(list, item)
	}
	raw, err := json.Marshal(map[string]any{"amendments": list})
	if err != nil {
		return nil, appErr(err)
	}
	return raw, nil
}
