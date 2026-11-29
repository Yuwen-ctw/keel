// 設定變更草稿修改的共用邏輯（純函式）
import type { ApiError } from './api'
import { categoryLabel, type Category } from './catalog'
import { NUTRIENTS, type FoodInput } from './diet'
import { describeOp, type SettingsFood, type SettingsOp, type SettingsPayload } from './settingsOps'

// 可在草稿卡片修改的九種 op
export const EDITABLE_OPS: readonly string[] = [
  'category_create',
  'category_rename',
  'category_merge',
  'category_archive',
  'budget_rule_create',
  'nutrient_target_set',
  'food_create',
  'food_update',
  'food_archive',
]

// 每個 op 都可修改才開放修改
export function canEditSettings(s: SettingsPayload): boolean {
  return s.ops.every((o) => EDITABLE_OPS.includes(o.op))
}

export function replaceOp(ops: SettingsOp[], i: number, op: SettingsOp): SettingsOp[] {
  return ops.map((o, j) => (j === i ? op : o))
}

export function removeOp(ops: SettingsOp[], i: number): SettingsOp[] {
  return ops.filter((_, j) => j !== i)
}

// 草稿中的食物轉成表單用的 FoodInput；缺欄位補預設，recipe 才帶 ingredients。
// 營養素與 FoodForm 送出時一致：空白或缺少為 '0'，recipe 由食材加總、一律為 '0'
export function toFoodInput(f: SettingsFood): FoodInput {
  const kind = f.kind === 'recipe' ? 'recipe' : 'food'
  const nutrient = (v: string | undefined) => (kind === 'recipe' ? '0' : v?.trim() || '0')
  const out: FoodInput = {
    kind,
    name: f.name ?? '',
    brand: f.brand ?? '',
    base_amount: f.base_amount ?? '',
    base_unit: f.base_unit ?? '',
    nutrients: Object.fromEntries(NUTRIENTS.map((n) => [n.key, nutrient(f.nutrients?.[n.key])])) as FoodInput['nutrients'],
    source: f.source ?? 'user',
    source_urls: f.source_urls ?? [],
    looked_up_at: f.looked_up_at ?? null,
    units: (f.units ?? []).map((u) => ({ name: u.name, amount: u.amount })),
  }
  if (kind === 'recipe') out.ingredients = (f.ingredients ?? []).map((i) => ({ ...i }))
  return out
}

// 正規化後比較（鍵序固定）
function normalize(f: FoodInput) {
  return JSON.stringify([
    f.kind,
    f.name,
    f.brand,
    f.base_amount,
    f.base_unit,
    NUTRIENTS.map((n) => f.nutrients[n.key]),
    f.source,
    f.source_urls,
    f.looked_up_at,
    f.units.map((u) => [u.name, u.amount]),
    f.kind === 'recipe' ? (f.ingredients ?? []).map((i) => [i.food_id, i.quantity, i.unit]) : [],
  ])
}

export function sameFood(a: FoodInput, b: FoodInput): boolean {
  return normalize(a) === normalize(b)
}

// 套上修改後的食物；來源改為使用者自訂
export function markEdited(op: SettingsOp, food: FoodInput): SettingsOp {
  if (op.op === 'food_create') return { ...op, food: { ...food, source: 'user' } }
  if (op.op === 'food_update') {
    const { from_lookup: _drop, ...rest } = op
    void _drop
    return { ...rest, food }
  }
  return { ...op, food }
}

export interface RoutedError {
  field?: string
  message: string
}

// 依錯誤欄位判斷屬於哪一項：本項取出欄位名，其他項加上項次與描述。
// removed 為移除請求中被移除的項次：錯誤的 ops[j] 指送出的陣列（少一項），
// j >= removed 換回原本的 j + 1，且一律是其他項的錯誤（被移除的項目已不在送出內容）
export function routeError(e: ApiError, index: number, s: SettingsPayload, removed?: number): RoutedError {
  const m = /^ops\[(\d+)\](?:\.(.+))?$/.exec(e.field ?? '')
  if (!m) return { message: e.message }
  let j = Number(m[1])
  if (removed !== undefined && j >= removed) j++
  if (removed !== undefined || j !== index) {
    const op = s.ops[j]
    return { message: op ? `第 ${j + 1} 項（${describeOp(op, s)}）：${e.message}` : `第 ${j + 1} 項：${e.message}` }
  }
  if (!m[2]) return { message: e.message }
  const field = m[2].startsWith('food.') ? m[2].slice(5) : m[2]
  return { field, message: e.message }
}

export interface Choice {
  value: string
  label: string
}

// 分類的幣別（值可為資料庫 ID 或 `ref:<代稱>`）：非預算或找不到為 null；
// 預算取自己的幣別，沒有就沿用上層，最後預設 TWD
export function categoryCurrency(cats: Category[], s: SettingsPayload, value: string, index: number): string | null {
  const walk = (v: string, depth: number): string | null => {
    let kind: string | undefined
    let currency: string | null | undefined
    let parent: string | null | undefined
    if (v.startsWith('ref:')) {
      const o = s.ops.find((x, k) => k < index && x.op === 'category_create' && x.ref === v.slice(4))
      if (!o) return null
      ;({ kind, currency, parent_id: parent } = o)
    } else {
      const c = cats.find((x) => x.id === v)
      if (!c) return null
      ;({ kind, currency, parent_id: parent } = c)
    }
    if (kind !== 'budget') return null
    if (currency) return currency
    return (parent && depth < 10 && walk(parent, depth + 1)) || 'TWD'
  }
  return walk(value, 0)
}

// 分類下拉選項：使用中的同種類分類，加上同草稿前面項目新增的分類
export function categoryChoices(
  cats: Category[],
  s: SettingsPayload,
  index: number,
  opts: { kind: string; topOnly?: boolean; currency?: string | null; excludeId?: string },
): Choice[] {
  const cur = (v: string) => categoryCurrency(cats, s, v, index)
  const out: Choice[] = cats
    .filter((c) => c.kind === opts.kind && c.status === 'active' && !c.merged_into)
    .filter((c) => !opts.topOnly || c.parent_id === null)
    .filter((c) => opts.currency == null || cur(c.id) === opts.currency)
    .map((c) => ({ value: c.id, label: categoryLabel(cats, c.id) }))
  s.ops.forEach((o, j) => {
    if (j >= index || o.op !== 'category_create' || o.kind !== opts.kind || !o.ref) return
    if (opts.topOnly && o.parent_id) return
    if (opts.currency != null && cur(`ref:${o.ref}`) !== opts.currency) return
    out.push({ value: `ref:${o.ref}`, label: o.name ?? '' })
  })
  return out.filter((c) => c.value !== opts.excludeId)
}
