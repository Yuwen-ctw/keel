package diet

import (
	"bytes"
	"encoding/json"

	"keel/internal/platform/apperr"
)

// DecodeFoodInput 是 FoodInput 唯一的 JSON 解碼入口（HTTP 與草稿 new_foods 共用）：
// 拒絕未知欄位與多餘內容；營養素的錯誤帶欄位路徑（例如 nutrients.energy）。
// field 非空時，所有錯誤的欄位都加上這個前綴（例如 new_foods[0].food）；為空時用 body。
func DecodeFoodInput(raw []byte, field string) (FoodInput, error) {
	var in FoodInput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(&in)
	if err == nil && dec.More() {
		err = errTrailing
	}
	if err != nil {
		if ae, ok := err.(*apperr.Error); ok && ae.Code == "invalid" {
			if field == "" {
				return FoodInput{}, ae
			}
			return FoodInput{}, prefixed(ae, field)
		}
		if field == "" {
			field = "body"
		}
		return FoodInput{}, apperr.Invalid(field, "食物定義格式錯誤")
	}
	return in, nil
}

var errTrailing = apperr.Invalid("body", "多餘的內容")
