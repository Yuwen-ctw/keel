package diet

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"keel/internal/platform/clock"
	"keel/internal/platform/inputdef"
)

// FoodDef 是食品輸入格式的定義，只用於說明與欄位比對；整理規則需要寫入時間，請用 FoodDefAt。
// now 為零值時 Normalize 不補查詢日期。
var FoodDef = FoodDefAt(time.Time{})

// FoodDefAt 回傳食品輸入格式的定義，now 是補寫查詢日期時用的寫入時間。
// 飲食草稿的 new_foods[].food、設定變更的 food_create／food_update 與食品 API 共用同一份：
//   - Normalize（HTTP 與 AI 都套用）：source=web 而缺 looked_up_at 時補 now（UTC，截到秒）。
//   - AINormalize（只在 AI 入口）：刪 save、ref；source 不是 web 時刪 looked_up_at；
//     source=web 時，空字串視為缺少，只有日期（YYYY-MM-DD）視為該日 Asia/Taipei 00:00。
func FoodDefAt(now time.Time) *inputdef.Def {
	fillNow := func(m map[string]any) {
		if now.IsZero() {
			return
		}
		m["looked_up_at"] = now.UTC().Truncate(time.Second).Format(time.RFC3339)
	}
	return &inputdef.Def{
		Name: "food",
		Fields: []inputdef.Field{
			{Name: "kind", Kind: inputdef.KindString, Required: true, Enum: []string{"food", "recipe"}},
			{Name: "name", Kind: inputdef.KindString, Required: true},
			{Name: "brand", Kind: inputdef.KindString},
			{Name: "base_amount", Kind: inputdef.KindDecimal, Required: true, Desc: "營養素對應的份量"},
			{Name: "base_unit", Kind: inputdef.KindString, Required: true},
			{Name: "nutrients", Kind: inputdef.KindObject,
				Desc: "對應 base_amount 個 base_unit；鍵為 " + strings.Join(NutrientKeys, "、") + "，未知為 0；recipe 會忽略"},
			{Name: "source", Kind: inputdef.KindString, Enum: []string{"label", "web", "estimate", "user"}},
			{Name: "looked_up_at", Kind: inputdef.KindTime, Desc: "只有 source=web"},
			{Name: "units", Kind: inputdef.KindArray, Desc: "換算單位，name 等於 amount 個 base_unit", Elem: &inputdef.Def{
				Name: "unit",
				Fields: []inputdef.Field{
					{Name: "name", Kind: inputdef.KindString, Required: true},
					{Name: "amount", Kind: inputdef.KindDecimal, Required: true},
				},
			}},
			{Name: "ingredients", Kind: inputdef.KindArray, Desc: "只有 recipe，至少一項", Elem: &inputdef.Def{
				Name: "ingredient",
				Fields: []inputdef.Field{
					{Name: "food_id", Kind: inputdef.KindString, Required: true, Ref: "f"},
					{Name: "quantity", Kind: inputdef.KindDecimal, Required: true},
					{Name: "unit", Kind: inputdef.KindString, Required: true},
				},
			}},
			// 舊欄位，內容忽略；隨舊來源一併移除。
			{Name: "source_urls", Kind: inputdef.KindArray, Desc: "已停用，內容忽略"},
		},
		Normalize: func(m map[string]any) {
			if m["source"] == "web" && m["looked_up_at"] == nil {
				fillNow(m)
			}
		},
		AINormalize: func(m map[string]any) {
			delete(m, "save")
			delete(m, "ref")
			if m["source"] != "web" {
				delete(m, "looked_up_at")
				return
			}
			s, ok := m["looked_up_at"].(string)
			if !ok {
				return
			}
			s = strings.TrimSpace(s)
			if s == "" {
				delete(m, "looked_up_at")
				fillNow(m)
				return
			}
			if d, err := time.ParseInLocation(time.DateOnly, s, clock.Taipei()); err == nil {
				m["looked_up_at"] = d.Format(time.RFC3339)
			}
		},
	}
}

// normalizeFoodJSON 對食品 JSON 套用 Normalize（HTTP 與 AI 共用的部分）；不是物件或無法處理時原樣回傳，
// 留給解碼回報錯誤。數字以 json.Number 保留原樣，不損失精度。
func normalizeFoodJSON(raw []byte, now time.Time) []byte {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil || dec.More() {
		return raw
	}
	FoodDefAt(now).Apply(m, false)
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

// normalizeFoodInput 對已解碼的 FoodInput 套用 Normalize（以 at 為寫入時間）。
func normalizeFoodInput(in FoodInput, at time.Time) (FoodInput, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return in, err
	}
	return DecodeFoodInput(normalizeFoodJSON(raw, at), "")
}
