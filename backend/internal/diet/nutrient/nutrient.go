// Package nutrient 定義九項營養素與其 JSON 格式；只依賴 decimal 與 apperr，
// 讓 cmd/migrate 等不需要 HTTP 與驗證的程式也能使用。
package nutrient

import (
	"bytes"
	"encoding/json"

	"github.com/shopspring/decimal"

	"keel/internal/platform/apperr"
)

// Keys 是固定的九項營養素鍵（單位：energy kcal、sodium mg，其餘 g）。
var Keys = []string{"energy", "protein", "fat", "saturated_fat", "trans_fat", "carbohydrate", "sugar", "sodium", "fiber"}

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

// Fields 依 Keys 的順序回傳各欄位的指標。
func (n *Nutrients) Fields() []*decimal.Decimal {
	return []*decimal.Decimal{&n.Energy, &n.Protein, &n.Fat, &n.SaturatedFat, &n.TransFat,
		&n.Carbohydrate, &n.Sugar, &n.Sodium, &n.Fiber}
}

// Get 依鍵取值；不認得的鍵回傳 0。
func (n Nutrients) Get(key string) decimal.Decimal {
	for i, k := range Keys {
		if k == key {
			return *n.Fields()[i]
		}
	}
	return decimal.Zero
}

// Add 逐項相加。
func (n Nutrients) Add(o Nutrients) Nutrients {
	var out Nutrients
	a, b, c := n.Fields(), o.Fields(), out.Fields()
	for i := range c {
		*c[i] = a[i].Add(*b[i])
	}
	return out
}

// Equal 判斷九項營養素數值是否都相同（不看小數位數的寫法，例如 1 與 1.0 相同）。
func (n Nutrients) Equal(o Nutrients) bool {
	a, b := n.Fields(), o.Fields()
	for i := range a {
		if !a[i].Equal(*b[i]) {
			return false
		}
	}
	return true
}

// Places 是換算後營養保留的小數位數，與前端 scaleDecimal 相同。
const Places = 4

// ScaleRatio 逐項計算 營養 × num ÷ den：先乘後除，四捨五入到小數 4 位（剛好一半時遠離零）。
func (n Nutrients) ScaleRatio(num, den decimal.Decimal) Nutrients {
	var out Nutrients
	a, c := n.Fields(), out.Fields()
	for i := range c {
		*c[i] = a[i].Mul(num).DivRound(den, Places)
	}
	return out
}

// MarshalJSON 一律輸出九個鍵。
func (n Nutrients) MarshalJSON() ([]byte, error) {
	m := make(map[string]string, len(Keys))
	for i, p := range n.Fields() {
		m[Keys[i]] = p.String()
	}
	return json.Marshal(m)
}

// UnmarshalJSON 解碼營養素；錯誤的欄位為相對路徑（例如 energy），由 jsonx 接在本文內路徑之後。
func (n *Nutrients) UnmarshalJSON(b []byte) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return nil // null 視同未提供，全為 0
	}
	v, err := Parse(b, "")
	if err != nil {
		return err
	}
	*n = v
	return nil
}

// Parse 解碼營養素 JSON 物件：缺少的鍵為 0；值必須是非負的十進位字串，
// 不認得的鍵與型別錯誤都回 invalid，欄位為 prefix.<key>。
func Parse(raw []byte, prefix string) (Nutrients, error) {
	var out Nutrients
	var m map[string]json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&m); err != nil || m == nil {
		return out, apperr.Invalid(prefix, "營養素必須是物件")
	}
	targets := out.Fields()
	for key, v := range m {
		idx := -1
		for i, k := range Keys {
			if k == key {
				idx = i
				break
			}
		}
		field := key
		if prefix != "" {
			field = prefix + "." + key
		}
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
