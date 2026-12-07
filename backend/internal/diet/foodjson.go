package diet

import "keel/internal/platform/jsonx"

// DecodeFoodInput 是 FoodInput 唯一的 JSON 解碼入口（HTTP 與草稿 new_foods 共用）：
// 拒絕未知欄位與多餘內容；所有錯誤都帶欄位路徑（例如 nutrients.energy）。
// field 非空時，欄位都加上這個前綴（例如 new_foods[0].food）；為空時語法錯誤用 body，其餘為本文內路徑。
func DecodeFoodInput(raw []byte, field string) (FoodInput, error) {
	var in FoodInput
	if err := jsonx.DecodeBytes(raw, &in, field); err != nil {
		return FoodInput{}, err
	}
	return in, nil
}
