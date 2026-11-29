// Package diet 是飲食模組：食品資料庫、飲食紀錄與營養統計。
package diet

import "keel/internal/diet/nutrient"

// Nutrients 是九項營養素，定義於 nutrient 套件。
type Nutrients = nutrient.Nutrients

// NutrientKeys 是固定的九項營養素鍵，見 nutrient.Keys。
var NutrientKeys = nutrient.Keys

// ParseNutrients 解碼營養素 JSON 物件，見 nutrient.Parse。
func ParseNutrients(raw []byte, prefix string) (Nutrients, error) {
	return nutrient.Parse(raw, prefix)
}

// nutrientPlaces 是換算後營養保留的小數位數。
const nutrientPlaces = nutrient.Places
