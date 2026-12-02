import { api } from './api'
import { group, MINUS } from './money'
import type { DietEntry, EventDoc } from './events'
import { rangeParams, type RangePlan } from './recordRange'
import type { FoodTag } from './foodLabels'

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

export const FOOD_KIND_TEXT: Record<string, string> = { food: '食品', packaged: '食品', dish: '食品', recipe: '組合' }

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
  kind: 'food' | 'recipe'
  owner: 'me' | 'tfda'
  name: string
  aliases: string
  category: string
  description: string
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
  kind: 'food' | 'recipe'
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

export interface MealComponent {
  id?: string
  name: string
  food_id: string | null
  food_name?: string | null
  owner?: 'me' | 'tfda' | null
  quantity: string
  unit: string
  nutrients: Nutrients
  source: string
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
  components: MealComponent[]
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
  // 有值時取代 from、to（含預排參數）
  plan?: RangePlan
  q?: string
  includeDrafts?: boolean
}

// 四捨五入到小數一位（half away from zero），千分位，尾端 .0 省略；所有營養素一律如此顯示
export function formatNutrient(v: string): string {
  const m = /^\s*([+-])?(\d*)(?:\.(\d*))?\s*$/.exec(v)
  if (!m || (m[2] === '' && !m[3])) return '0'
  const frac = m[3] ?? ''
  let total = BigInt((m[2] || '0') + (frac + '0').slice(0, 1))
  if ((frac[1] ?? '0') >= '5') total += 1n
  if (total === 0n) return '0'
  const int = (total / 10n).toString()
  const d = (total % 10n).toString()
  const sign = m[1] === '-' ? MINUS : ''
  return `${sign}${group(int)}${d === '0' ? '' : '.' + d}`
}

// 十進位字串 → [整數值, 小數位數]；格式不符回傳 null
function parseDecimal(s: string): [bigint, number] | null {
  const m = /^(-?)(\d*)(?:\.(\d*))?$/.exec(s.trim())
  if (!m || (m[2] === '' && !m[3])) return null
  const frac = m[3] ?? ''
  const v = BigInt((m[2] || '0') + frac)
  return [m[1] === '-' ? -v : v, frac.length]
}

// value × num ÷ den，以 BigInt 精確計算，四捨五入（half away from zero）到小數 4 位並去掉尾端 0。
// 任一值格式不符或 den 為 0 時回傳原值。
export function scaleDecimal(value: string, num: string, den: string): string {
  const v = parseDecimal(value)
  const n = parseDecimal(num)
  const d = parseDecimal(den)
  if (!v || !n || !d || d[0] === 0n) return value
  const SCALE = 4
  // 結果 ×10^SCALE = V·N·10^(dScale+SCALE) / (D·10^(vScale+nScale))
  let top = v[0] * n[0] * 10n ** BigInt(d[1] + SCALE)
  let bottom = d[0] * 10n ** BigInt(v[1] + n[1])
  if (bottom < 0n) {
    top = -top
    bottom = -bottom
  }
  const neg = top < 0n
  const abs = neg ? -top : top
  let q = abs / bottom
  if ((abs % bottom) * 2n >= bottom) q += 1n
  const digits = q.toString().padStart(SCALE + 1, '0')
  const int = digits.slice(0, -SCALE)
  const frac = digits.slice(-SCALE).replace(/0+$/, '')
  const out = frac ? `${int}.${frac}` : int
  return neg && q !== 0n ? `-${out}` : out
}

function qs(params: Record<string, string | undefined>): string {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) if (v) p.set(k, v)
  const s = p.toString()
  return s ? `?${s}` : ''
}

// upcoming 為今天以後的已確認與草稿，只在帶預排參數時才有，缺時為 []
export async function listMeals(q: MealQuery): Promise<{ entries: MealEntry[]; upcoming: MealEntry[] }> {
  const range = q.plan ? rangeParams(q.plan) : { from: q.from, to: q.to }
  const query = qs({ ...range, q: q.q, include_drafts: q.includeDrafts ? 'true' : undefined })
  const r = await api<{ entries: MealEntry[]; upcoming?: MealEntry[] }>('GET', `/v1/diet/meals${query}`)
  return { entries: r.entries, upcoming: r.upcoming ?? [] }
}

export function dietDraftSummary(): Promise<{ count: number; energy: string }> {
  return api('GET', '/v1/diet/drafts/summary')
}

export function nutritionSummary(from: string, to: string, period: string): Promise<SummaryResult> {
  return api('GET', `/v1/nutrition/summary${qs({ from, to, period })}`)
}

export type FoodScope = 'mine' | 'all' | 'tfda'

// 分頁搜尋食品：offset 為起始筆數，hasMore 表示還有下一頁
export async function searchFoods(
  q: string,
  opts: { limit: number; scope: FoodScope; offset?: number; tag?: FoodTag },
): Promise<{ foods: Food[]; hasMore: boolean }> {
  const query = qs({
    q,
    limit: String(opts.limit),
    offset: opts.offset ? String(opts.offset) : undefined,
    scope: opts.scope === 'mine' ? undefined : opts.scope,
    tag: opts.tag,
  })
  const r = await api<{ foods: Food[]; has_more?: boolean }>('GET', `/v1/diet/foods${query}`)
  return { foods: r.foods, hasMore: r.has_more ?? false }
}

export async function listArchivedFoods(q = ''): Promise<Food[]> {
  return (await api<{ foods: Food[] }>('GET', `/v1/diet/foods${qs({ q, archived: '1', limit: '100' })}`)).foods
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

export async function deleteFood(id: string): Promise<void> {
  await api('DELETE', `/v1/diet/foods/${id}`)
}

export async function unarchiveFood(id: string): Promise<void> {
  await api('POST', `/v1/diet/foods/${id}/unarchive`)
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

// 十進位字串精確相加（BigInt，對齊小數位後相加並去掉尾端 0）
function addDecimals(values: string[]): string {
  const parsed = values.map((v) => {
    const p = parseDecimal(v)
    if (!p) throw new Error(`非數值：${v}`)
    return p
  })
  const scale = parsed.reduce((m, p) => Math.max(m, p[1]), 0)
  const total = parsed.reduce((sum, [v, sc]) => sum + v * 10n ** BigInt(scale - sc), 0n)
  const neg = total < 0n
  const digits = (neg ? -total : total).toString().padStart(scale + 1, '0')
  const int = digits.slice(0, digits.length - scale)
  const frac = digits.slice(digits.length - scale).replace(/0+$/, '')
  const out = frac ? `${int}.${frac}` : int
  return neg ? `-${out}` : out
}

// 各營養素加總（空陣列為全 0）
export function sumNutrients(list: Nutrients[]): Nutrients {
  const out = {} as Nutrients
  for (const { key } of NUTRIENTS) out[key] = addDecimals(list.map((n) => n[key]))
  return out
}

// 明細各營養素加總
export function sumComponents(list: MealComponent[]): Nutrients {
  return sumNutrients(list.map((c) => c.nutrients))
}

// 依基準食品與新份量重算明細：營養素 = 基準營養素 × 新份量 ÷ 基準份量
export function scaleComponent(c: MealComponent, base: Food, quantity: string): MealComponent {
  const nutrients = {} as Nutrients
  for (const { key } of NUTRIENTS) nutrients[key] = scaleDecimal(base.nutrients[key], quantity, base.base_amount)
  return { ...c, food_id: base.id, quantity, unit: base.base_unit, nutrients, source: base.source }
}

// 一單位等於幾個基準單位：基準單位為 1，換算單位為其單位量，食品沒有這個單位時為 null
export function foodUnitAmount(food: Food, unit: string): string | null {
  if (unit === food.base_unit) return '1'
  return food.units?.find((u) => u.name === unit)?.amount ?? null
}

// 兩個十進位字串精確相乘
function mulDecimals(a: string, b: string): string | null {
  const x = parseDecimal(a)
  const y = parseDecimal(b)
  if (!x || !y) return null
  const scale = x[1] + y[1]
  const total = x[0] * y[0]
  const neg = total < 0n
  const digits = (neg ? -total : total).toString().padStart(scale + 1, '0')
  const int = digits.slice(0, digits.length - scale)
  const frac = digits.slice(digits.length - scale)
  return `${neg ? '-' : ''}${int}${frac ? '.' + frac : ''}`
}

// 食品在某用量下的營養：食品營養 × (用量 × 單位量) ÷ 基準用量；食品沒有這個單位或用量格式不符時為 null
export function nutrientsFor(food: Food, quantity: string, unit: string): Nutrients | null {
  const per = foodUnitAmount(food, unit)
  const base = per === null ? null : mulDecimals(quantity, per)
  if (base === null) return null
  const nutrients = {} as Nutrients
  for (const { key } of NUTRIENTS) nutrients[key] = scaleDecimal(food.nutrients[key], base, food.base_amount)
  return nutrients
}

// 以食品與用量（任一食品單位）產生明細：營養 = 食品營養 × (用量 × 單位量) ÷ 基準用量，與後端 ToBase 相同；
// 食品沒有這個單位時回傳 null
export function componentFor(c: MealComponent, food: Food, quantity: string, unit: string): MealComponent | null {
  const nutrients = nutrientsFor(food, quantity, unit)
  if (!nutrients) return null
  return {
    ...c,
    name: food.name,
    food_id: food.id,
    food_name: food.name,
    owner: food.owner,
    quantity,
    unit,
    nutrients,
    source: food.source,
  }
}

// 替換食品時的用量：原單位在新食品可用時保留原用量；否則改用 fallback 並標示待確認
export function replacementAmount(
  food: Food,
  quantity: string,
  unit: string,
  fallback: { quantity: string; unit: string },
): { quantity: string; unit: string; needsReview: boolean } {
  if (foodUnitAmount(food, unit) !== null) return { quantity, unit, needsReview: false }
  return { ...fallback, needsReview: true }
}

// 大於 0 的十進位字串（不含正負號與指數）
export function isPositiveDecimal(s: string): boolean {
  const t = s.trim()
  return /^(?:\d+(?:\.\d*)?|\.\d+)$/.test(t) && /[1-9]/.test(t)
}

// 送給後端的一項明細（去掉唯讀的 id、food_name、owner）
export function componentInput(c: MealComponent): Omit<MealComponent, 'id' | 'food_name' | 'owner'> {
  return { name: c.name, food_id: c.food_id, quantity: c.quantity, unit: c.unit, nutrients: c.nutrients, source: c.source }
}

// 修改已入帳紀錄的明細：帶上原明細 id，後端據此讓沒變動的項目沿用原本的營養快照
export function amendComponentInput(c: MealComponent): Omit<MealComponent, 'food_name' | 'owner'> {
  return c.id ? { id: c.id, ...componentInput(c) } : componentInput(c)
}

// 草稿紀錄寫回前的形狀：有明細的紀錄營養與來源由後端依明細決定，不可一併送出
export function draftEntryInput(e: Partial<DietEntry>): Partial<DietEntry> {
  if (!e.components?.length) return e
  const { nutrients: _n, source: _s, ...rest } = e
  return { ...rest, food_id: null, food_ref: null, components: e.components.map(componentInput) }
}

// 將拆解明細存成組合（食品）
export function saveAsRecipe(name: string, components: MealComponent[]): Promise<Food> {
  return api('POST', '/v1/diet/foods/from-components', { name, components: components.map(componentInput) })
}
