// Package diet 是飲食模組：食品資料庫、飲食紀錄與營養統計。
package diet

import (
	"bytes"
	"encoding/json"

	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
)

// NutrientKeys 是固定的九項營養素鍵（單位：energy kcal、sodium mg，其餘 g）。
var NutrientKeys = []string{"energy", "protein", "fat", "saturated_fat", "trans_fat", "carbohydrate", "sugar", "sodium", "fiber"}

// Nutrients 是九項營養素；不知道的營養素為 0，不使用空值。
// JSON 為九個鍵、值為十進位字串。
type Nutrients struct {
	Energy       decimal.Decimal
	Protein      decimal.Decimal
	Fat          decimal.Decimal
	SaturatedFat decimal.Decimal
	TransFat     decimal.Decimal
	Carbohydrate decimal.Decimal
	Sugar        decimal.Decimal
	Sodium       decimal.Decimal
	Fiber        decimal.Decimal
}

// fields 依 NutrientKeys 的順序回傳各欄位的指標。
func (n *Nutrients) fields() []*decimal.Decimal {
	return []*decimal.Decimal{&n.Energy, &n.Protein, &n.Fat, &n.SaturatedFat, &n.TransFat,
		&n.Carbohydrate, &n.Sugar, &n.Sodium, &n.Fiber}
}

// Get 依鍵取值；不認得的鍵回傳 0。
func (n Nutrients) Get(key string) decimal.Decimal {
	for i, k := range NutrientKeys {
		if k == key {
			return *n.fields()[i]
		}
	}
	return decimal.Zero
}

// Add 逐項相加。
func (n Nutrients) Add(o Nutrients) Nutrients {
	var out Nutrients
	a, b, c := n.fields(), o.fields(), out.fields()
	for i := range c {
		*c[i] = a[i].Add(*b[i])
	}
	return out
}

// nutrientPlaces 是換算後營養保留的小數位數，與前端 scaleDecimal 相同。
const nutrientPlaces = 4

// ScaleRatio 逐項計算 營養 × num ÷ den：先乘後除，四捨五入到小數 4 位（剛好一半時遠離零）。
func (n Nutrients) ScaleRatio(num, den decimal.Decimal) Nutrients {
	var out Nutrients
	a, c := n.fields(), out.fields()
	for i := range c {
		*c[i] = a[i].Mul(num).DivRound(den, nutrientPlaces)
	}
	return out
}

// MarshalJSON 一律輸出九個鍵。
func (n Nutrients) MarshalJSON() ([]byte, error) {
	m := make(map[string]string, len(NutrientKeys))
	for i, p := range n.fields() {
		m[NutrientKeys[i]] = p.String()
	}
	return json.Marshal(m)
}

// UnmarshalJSON 以 "nutrients" 為欄位前綴解碼，見 ParseNutrients。
func (n *Nutrients) UnmarshalJSON(b []byte) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return nil // null 視同未提供，全為 0
	}
	v, err := ParseNutrients(b, "nutrients")
	if err != nil {
		return err
	}
	*n = v
	return nil
}

// ParseNutrients 解碼營養素 JSON 物件：缺少的鍵為 0；值必須是非負的十進位字串，
// 不認得的鍵與型別錯誤都回 invalid，欄位為 prefix.<key>。
func ParseNutrients(raw []byte, prefix string) (Nutrients, error) {
	var out Nutrients
	var m map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&m); err != nil || m == nil {
		return out, apperr.Invalid(prefix, "營養素必須是物件")
	}
	targets := out.fields()
	for key, v := range m {
		idx := -1
		for i, k := range NutrientKeys {
			if k == key {
				idx = i
				break
			}
		}
		field := prefix + "." + key
		if idx < 0 {
			return Nutrients{}, apperr.Invalid(field, "不支援的營養素")
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return Nutrients{}, apperr.Invalid(field, "營養素必須是十進位字串")
		}
		d, err := decimal.NewFromString(s)
		if err != nil {
			return Nutrients{}, apperr.Invalid(field, "營養素必須是數字")
		}
		if d.IsNegative() {
			return Nutrients{}, apperr.Invalid(field, "營養素不可為負數")
		}
		*targets[idx] = d
	}
	return out, nil
}
