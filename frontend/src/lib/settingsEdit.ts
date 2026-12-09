// 設定變更草稿修改的共用邏輯（純函式）
import type { ApiError } from './api'
import { categoryLabel, type Category } from './catalog'
import { NUTRIENTS, type FoodInput } from './diet'
import { routeItemError } from './itemErrors'
import { foodFormValue, foodInputFromForm } from './foodForm'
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
// removed 為真表示錯誤來自移除請求：錯誤的 ops[j] 指送出的陣列（少一項），
// j >= 被移除的項次（index）換回原本的 j + 1，且一律是其他項的錯誤（被移除的項目已不在送出內容）
export function routeError(e: ApiError, index: number, s: SettingsPayload, removed?: boolean): RoutedError {
  const r = routeItemError(e, 'ops', index, !!removed, (j) => {
    const op = s.ops[j]
    return op ? describeOp(op, s) : null
  })
  return r.field?.startsWith('food.') ? { ...r, field: r.field.slice(5) } : r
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

// ---- 非食品 op 的表單欄位（SettingsOpFields 與外框共用）----

// 新增分類依種類與上層顯示的欄位
export function categoryCreateShows(op: SettingsOp): { parent: boolean; nature: boolean; currency: boolean } {
  const kind = op.kind ?? 'expense'
  return { parent: kind !== 'tag', nature: kind === 'expense', currency: kind === 'budget' && !op.parent_id }
}

// 各操作目前顯示的表單欄位；不在其中的錯誤欄位顯示在表單上方
const OP_FORM_FIELDS: Record<string, string[]> = {
  category_rename: ['name'],
  category_merge: ['id', 'into'],
  category_archive: ['id'],
  budget_rule_create: ['expense_category_id', 'budget_id', 'effective_from'],
  nutrient_target_set: ['min', 'max'],
  food_archive: ['id'],
}
export function settingsOpFieldKeys(op: SettingsOp): string[] {
  if (op.op !== 'category_create') return OP_FORM_FIELDS[op.op] ?? []
  const show = categoryCreateShows(op)
  const out = ['kind', 'name']
  if (show.parent) out.push('parent_id')
  if (show.nature) out.push('nature')
  if (show.currency) out.push('currency')
  return out
}

// 送出前整理表單編輯後的 op：去掉前後空白、空值欄位一律不帶；新增分類只帶目前顯示的欄位。
// orig 為草稿原本的 op（保留 ref、id 等不在表單上的鍵）
export function cleanSettingsOp(op: SettingsOp, orig: SettingsOp): SettingsOp {
  const t = (s: string | null | undefined) => (s ?? '').trim()
  const pick = (base: SettingsOp, fields: Partial<Record<keyof SettingsOp, string | null | undefined>>) => {
    const out: SettingsOp = { ...base }
    for (const [k, v] of Object.entries(fields)) if (t(v)) (out as unknown as Record<string, string>)[k] = t(v)
    return out
  }
  const id = orig.id === undefined ? {} : { id: orig.id }
  switch (orig.op) {
    case 'category_create': {
      const show = categoryCreateShows(op)
      const currency = op.currency ?? 'TWD'
      // 原本沒帶幣別、目前仍是預設 TWD 時不帶，避免其他修改讓描述多出幣別
      const keepCurrency = show.currency && (currency !== 'TWD' || !!orig.currency)
      return pick(orig.ref === undefined ? { op: orig.op } : { op: orig.op, ref: orig.ref }, {
        kind: op.kind ?? 'expense',
        name: op.name,
        parent_id: show.parent ? op.parent_id : '',
        nature: show.nature ? op.nature : '',
        currency: keepCurrency ? currency : '',
      })
    }
    case 'category_rename':
      return pick({ op: orig.op, ...id }, { name: op.name })
    case 'category_merge':
      return pick({ op: orig.op }, { id: op.id, into: op.into })
    case 'category_archive':
    case 'food_archive':
      return pick({ op: orig.op }, { id: op.id })
    case 'budget_rule_create':
      return pick({ op: orig.op }, { expense_category_id: op.expense_category_id, budget_id: op.budget_id, effective_from: op.effective_from })
    case 'nutrient_target_set':
      return pick({ op: orig.op, nutrient: orig.nutrient }, { min: op.min, max: op.max })
    default:
      return orig
  }
}

// 正規化後比較兩個 op：去掉空值、固定鍵序
export function sameSettingsOp(a: SettingsOp, b: SettingsOp): boolean {
  const norm = (op: SettingsOp) => {
    const o: Record<string, unknown> = { ...op }
    const keys = Object.keys(o)
      .filter((k) => o[k] !== undefined && o[k] !== null && o[k] !== '')
      .sort()
    return JSON.stringify(keys.map((k) => [k, o[k]]))
  }
  return norm(a) === norm(b)
}

// ---- 食品 op ----

// 食品欄位區上的錯誤欄位：units[0].name、ingredients[1].quantity 等歸到該區塊，
// nutrients.<營養素> 顯示在該營養素下方；不在欄位區的回傳空字串（顯示在上方）
const FOOD_FORM_FIELDS = ['kind', 'name', 'brand', 'base_amount', 'base_unit', 'units', 'ingredients']
export function foodErrorField(field: string): string {
  if (NUTRIENTS.some((n) => field === `nutrients.${n.key}`)) return field
  const f = field.split(/[.[]/)[0]
  return FOOD_FORM_FIELDS.includes(f) ? f : ''
}

// 表單編輯後要送出的 op；與原本相同時為 null。
// 食品 op 的 food 存的是表單值：整理後與原本的食品比較，有改才套上（來源改為使用者自訂）
export function settingsOpResult(op: SettingsOp, orig: SettingsOp): SettingsOp | null {
  if (orig.op === 'food_create' || orig.op === 'food_update') {
    const input = foodInputFromForm(foodFormValue(op.food ?? {}))
    return sameFood(toFoodInput(orig.food ?? {}), input) ? null : markEdited(orig, input)
  }
  const cleaned = cleanSettingsOp(op, orig)
  return sameSettingsOp(cleaned, orig) ? null : cleaned
}
