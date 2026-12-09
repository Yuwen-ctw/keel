import { NUTRIENTS, type FoodInput, type FoodUnit, type NutrientKey, type Nutrients } from './diet'
import type { SettingsFood } from './settingsOps'

// 食品表單的值：食品資料庫的編輯頁（FoodForm）與設定變更的食品 op 共用。
// 輸入中不整理空白，送出時才以 foodInputFromForm 整理

export interface FoodIngRow {
  food_id: string
  quantity: string
  unit: string
  review?: boolean // 替換後用量待確認，修改數量或單位後解除；不送出
}

export interface FoodFormValue {
  kind: 'food' | 'recipe'
  name: string
  brand: string
  base_amount: string
  base_unit: string
  nutrients: Nutrients
  units: FoodUnit[]
  ingredients: FoodIngRow[]
  // 不在表單上，原樣帶回
  source: string
  looked_up_at: string | null
}

export const zeroFoodNutrients = (): Nutrients =>
  Object.fromEntries(NUTRIENTS.map((n) => [n.key, '0'])) as Record<NutrientKey, string>

// 食品內容 → 表單值：缺的欄位補預設、缺的營養素補 0；對自己的輸出不變
export function foodFormValue(f: SettingsFood | FoodInput): FoodFormValue {
  const given = Object.fromEntries(Object.entries(f.nutrients ?? {}).filter(([, v]) => v != null))
  return {
    kind: f.kind === 'recipe' ? 'recipe' : 'food',
    name: f.name ?? '',
    brand: f.brand ?? '',
    base_amount: f.base_amount ?? '',
    base_unit: f.base_unit ?? '',
    nutrients: { ...zeroFoodNutrients(), ...given },
    units: (f.units ?? []).map((u) => ({ ...u })),
    ingredients: (f.ingredients ?? []).map((i) => ({ ...i })),
    source: f.source ?? 'user',
    looked_up_at: f.looked_up_at ?? null,
  }
}

// 送出整理：去除空白；食品營養空白為 0、不帶食材；組合營養一律 0（由食材加總）並帶食材
export function foodInputFromForm(v: FoodFormValue): FoodInput {
  const recipe = v.kind === 'recipe'
  const input: FoodInput = {
    kind: v.kind,
    name: v.name.trim(),
    brand: v.brand.trim(),
    base_amount: v.base_amount.trim(),
    base_unit: v.base_unit.trim(),
    nutrients: recipe
      ? zeroFoodNutrients()
      : (Object.fromEntries(NUTRIENTS.map((n) => [n.key, String(v.nutrients[n.key] ?? '').trim() || '0'])) as Nutrients),
    source: v.source,
    looked_up_at: v.looked_up_at,
    units: v.units.map((u) => ({ name: u.name.trim(), amount: u.amount.trim() })),
  }
  if (recipe) input.ingredients = v.ingredients.map((i) => ({ food_id: i.food_id, quantity: i.quantity.trim(), unit: i.unit }))
  return input
}

// 食品內容的送出整理（補預設再整理空白）：設定變更的食品 op 與飲食草稿的新食品共用，同樣的輸入得到同樣的內容
export const normalizeFoodInput = (f: SettingsFood | Partial<FoodInput>): FoodInput => foodInputFromForm(foodFormValue(f as SettingsFood))
