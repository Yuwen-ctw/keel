import { api } from './api'
import { formatMoney } from './money'
import type { EventDoc } from './events'

export type NutrientKey =
  | 'energy'
  | 'protein'
  | 'fat'
  | 'saturated_fat'
  | 'trans_fat'
  | 'carbohydrate'
  | 'sugar'
  | 'sodium'
  | 'fiber'

export const NUTRIENTS: { key: NutrientKey; label: string; unit: 'kcal' | 'g' | 'mg' }[] = [
  { key: 'energy', label: '熱量', unit: 'kcal' },
  { key: 'protein', label: '蛋白質', unit: 'g' },
  { key: 'fat', label: '脂肪', unit: 'g' },
  { key: 'saturated_fat', label: '飽和脂肪', unit: 'g' },
  { key: 'trans_fat', label: '反式脂肪', unit: 'g' },
  { key: 'carbohydrate', label: '碳水化合物', unit: 'g' },
  { key: 'sugar', label: '糖', unit: 'g' },
  { key: 'sodium', label: '鈉', unit: 'mg' },
  { key: 'fiber', label: '膳食纖維', unit: 'g' },
]

export const MEAL_TAG_LABEL: Record<string, string> = {
  breakfast: '早餐',
  lunch: '午餐',
  dinner: '晚餐',
  snack: '點心',
}

// 九項營養素，值為十進位字串
export type Nutrients = Record<NutrientKey, string>

export interface FoodUnit {
  name: string
  amount: string
}
export interface FoodIngredient {
  food_id: string
  name: string
  quantity: string
  unit: string
}
export interface Food {
  id: string
  kind: string
  name: string
  brand: string
  base_amount: string
  base_unit: string
  nutrients: Nutrients
  source: string
  source_urls: string[]
  looked_up_at: string | null
  status: string
  units: FoodUnit[]
  ingredients: FoodIngredient[]
}
export interface FoodInput {
  kind: string
  name: string
  brand: string
  base_amount: string
  base_unit: string
  nutrients: Nutrients
  source: string
  source_urls: string[]
  looked_up_at: string | null
  units: FoodUnit[]
  ingredients?: { food_id: string; quantity: string; unit: string }[]
}

export interface MealEntry {
  id: string
  event_id: string
  event_status: string
  eaten_at: string
  eaten_on: string
  meal_tag: string | null
  name: string
  food_id: string | null
  quantity: string | null
  unit: string | null
  nutrients: Nutrients
  source: string
  note: string | null
}

export interface Target {
  nutrient: NutrientKey
  min: string | null
  max: string | null
}

export interface SummaryGroup {
  key: string
  from: string
  to: string
  days: number
  recorded_days: number
  values: Nutrients
  breaches: Record<string, { over: number; under: number }>
}
export interface SummaryResult {
  period: string
  from: string
  to: string
  groups: SummaryGroup[]
  targets: Target[]
}

export interface MealQuery {
  from?: string
  to?: string
  q?: string
  includeDrafts?: boolean
}

// 四捨五入到整數（half away from zero），千分位；所有營養素一律如此顯示
export function formatNutrient(v: string): string {
  return formatMoney(v)
}

function qs(params: Record<string, string | undefined>): string {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) if (v) p.set(k, v)
  const s = p.toString()
  return s ? `?${s}` : ''
}

export async function listMeals(q: MealQuery = {}): Promise<MealEntry[]> {
  const query = qs({ from: q.from, to: q.to, q: q.q, include_drafts: q.includeDrafts ? 'true' : undefined })
  return (await api<{ entries: MealEntry[] }>('GET', `/v1/diet/meals${query}`)).entries
}

export function dietDraftSummary(): Promise<{ count: number; energy: string }> {
  return api('GET', '/v1/diet/drafts/summary')
}

export function nutritionSummary(from: string, to: string, period: string): Promise<SummaryResult> {
  return api('GET', `/v1/nutrition/summary${qs({ from, to, period })}`)
}

export async function listFoods(q = '', limit?: number): Promise<Food[]> {
  const query = qs({ q, limit: limit ? String(limit) : undefined })
  return (await api<{ foods: Food[] }>('GET', `/v1/diet/foods${query}`)).foods
}

export function getFood(id: string): Promise<Food> {
  return api('GET', `/v1/diet/foods/${id}`)
}

export function saveFood(id: string | null, input: FoodInput): Promise<Food> {
  return id ? api('PUT', `/v1/diet/foods/${id}`, input) : api('POST', '/v1/diet/foods', input)
}

export async function archiveFood(id: string): Promise<void> {
  await api('POST', `/v1/diet/foods/${id}/archive`)
}

// 引用此食物的飲食紀錄筆數
export async function foodUsage(id: string): Promise<number> {
  return (await api<{ entries: number }>('GET', `/v1/diet/foods/${id}/usage`)).entries
}

export function reapplyFood(id: string): Promise<EventDoc> {
  return api('POST', `/v1/diet/foods/${id}/reapply`)
}

export async function listTargets(): Promise<Target[]> {
  return (await api<{ targets: Target[] }>('GET', '/v1/diet/targets')).targets
}

export function setTarget(key: NutrientKey, min: string | null, max: string | null): Promise<Target> {
  return api('PUT', `/v1/diet/targets/${key}`, { min, max })
}
