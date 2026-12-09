// 設定變更草稿：把後端的 op 轉成白話描述
import { FOOD_KIND_TEXT, formatNutrient, NUTRIENTS, type Food, type FoodInput } from './diet'
import { SOURCE_LABEL } from './foodLabels'
export interface SettingsOp {
  op: string
  ref?: string
  kind?: string
  name?: string
  parent_id?: string | null
  nature?: string
  currency?: string | null
  id?: string
  into?: string
  expense_category_id?: string
  budget_id?: string
  effective_from?: string
  nutrient?: string
  min?: string | null
  max?: string | null
  food?: SettingsFood | null
  from_lookup?: boolean
}
export interface SettingsFood {
  kind?: string
  name?: string
  brand?: string
  base_amount?: string
  base_unit?: string
  nutrients?: Partial<FoodInput['nutrients']>
  source?: string
  units?: { name: string; amount: string }[] | null
  looked_up_at?: string | null
  ingredients?: { food_id: string; quantity: string; unit: string }[] | null
}
export interface SettingsPayload {
  ops: SettingsOp[]
  names?: Record<string, string>
  refs?: Record<string, string>
  applied?: boolean
  // 營養門檻與預算規則套用前的值，鍵為 op 索引；null 代表原本沒有。舊的確認紀錄沒有這個欄位。
  before?: Record<string, Record<string, string | null>>
}

// 兩個可為空的數字字串是否相等（"60" 與 "60.0000" 相等）
export const sameNum = (a: string | null | undefined, b: string | null | undefined) =>
  a == null || b == null ? a == null && b == null : Number(a) === Number(b)

// 結構化的「標籤 原 → 新」；text 函式與項目定義共用
export interface DiffPart {
  label: string
  from: string
  to: string
}

const NONE = '無'
const nutrientOf = (key: string | undefined) => {
  const n = NUTRIENTS.find((x) => x.key === key)
  return { label: n?.label ?? key ?? '', unit: n?.unit ?? '' }
}
// 門檻一側的值：沒有為「無」，否則「數值 單位」
export const targetSideText = (v: string | null | undefined, unit: string): string => (v == null ? NONE : `${formatNutrient(v)} ${unit}`)

// 營養門檻相對原本值有變化的一側（下限、上限），沒有變化的不列
export function nutrientTargetDiffs(op: SettingsOp, before: Record<string, string | null>): DiffPart[] {
  const { unit } = nutrientOf(op.nutrient)
  const sides: [string, string | null | undefined, string | null | undefined][] = [
    ['下限', before.min, op.min],
    ['上限', before.max, op.max],
  ]
  return sides.filter(([, b, a]) => !sameNum(b, a)).map(([label, b, a]) => ({ label, from: targetSideText(b, unit), to: targetSideText(a, unit) }))
}

// 預算規則扣款預算的變化；不變（兩邊都沒有，或 UUID 不分大小寫相同：後端輸出小寫，op 照送來的字串保存）時為 null
export function budgetRuleDiff(
  op: SettingsOp,
  before: Record<string, string | null>,
  nameOf: (id: string | null | undefined) => string,
): DiffPart | null {
  const from = before.budget_id?.toLowerCase() || null
  const to = op.budget_id?.toLowerCase() || null
  if (from === to) return null
  return { label: '扣款預算', from: from ? nameOf(before.budget_id) : NONE, to: to ? nameOf(op.budget_id) : NONE }
}

// describeTargetChange 以原本值描述營養門檻的變化：只列有變化的一側；全部清除與不變另有寫法。
function describeTargetChange(op: SettingsOp, before: Record<string, string | null>): string {
  const { label, unit } = nutrientOf(op.nutrient)
  const show = (side: string, v: string | null | undefined) => (v == null ? NONE : `${side} ${targetSideText(v, unit)}`)
  const sides: [string, string | null | undefined, string | null | undefined][] = [
    ['下限', before.min, op.min],
    ['上限', before.max, op.max],
  ]
  const had = sides.filter(([, b]) => b != null)
  if (op.min == null && op.max == null) {
    return had.length ? `清除${label}門檻（原本${had.map(([s, b]) => show(s, b)).join('、')}）` : `清除${label}門檻`
  }
  const changed = nutrientTargetDiffs(op, before)
  if (!changed.length) return `${label}門檻：不變（${sides.filter(([, , a]) => a != null).map(([s, , a]) => show(s, a)).join('、')}）`
  if (!had.length) return `${label}門檻：無 → ${sides.filter(([, , a]) => a != null).map(([s, , a]) => show(s, a)).join('、')}`
  const side = (d: DiffPart, v: string) => (v === NONE ? NONE : `${d.label} ${v}`)
  return `${label}門檻：${changed.map((d) => `${side(d, d.from)} → ${side(d, d.to)}`).join('、')}`
}

const KIND_TEXT: Record<string, string> = { expense: '支出', income: '收入', budget: '預算', tag: '標籤' }

// 名稱查詢：`ref:<代稱>` 取同草稿 category_create 的名稱；其餘查 names
export function makeNameOf(s: SettingsPayload, extra?: (id: string) => string | undefined) {
  return (id: string | null | undefined): string => {
    if (!id) return ''
    if (id.startsWith('ref:')) {
      const r = id.slice(4)
      const op = s.ops.find((o) => o.op === 'category_create' && o.ref === r)
      if (op?.name) return op.name
      const real = s.refs?.[r]
      if (real && s.names?.[real]) return s.names[real]
    }
    return s.names?.[id] ?? extra?.(id) ?? id
  }
}

// 食材 ID：ref:<代稱> 取同草稿 food_create 的名稱，其餘查 names
export function makeFoodNameOf(s: SettingsPayload): (id: string) => string {
  const nameOf = makeNameOf(s)
  return (id) => {
    if (id.startsWith('ref:')) {
      const f = s.ops.find((o) => o.op === 'food_create' && o.ref === id.slice(4))
      if (f?.food?.name) return f.food.name
    }
    return nameOf(id)
  }
}

// index 為 op 在草稿中的位置；有對應的原本值（s.before）時，營養門檻與預算規則改以前後對照描述。
export function describeOp(op: SettingsOp, s: SettingsPayload, index?: number): string {
  const nameOf = makeNameOf(s)
  const foodNameOf = makeFoodNameOf(s)
  if (op.op.startsWith('metric_')) return '指標變更（此功能已移除）'
  const before = index === undefined ? undefined : s.before?.[String(index)]
  if (before && op.op === 'nutrient_target_set') return describeTargetChange(op, before)
  if (before && op.op === 'budget_rule_create' && 'budget_id' in before) {
    const head = `自 ${op.effective_from ?? ''} 起「${nameOf(op.expense_category_id)}」扣款預算：`
    const d = budgetRuleDiff(op, before, nameOf)
    return d ? `${head}${d.from} → ${d.to}` : `${head}${nameOf(op.budget_id)}（不變）`
  }
  switch (op.op) {
    case 'category_create': {
      const parent = op.parent_id ? `（上層：${nameOf(op.parent_id)}）` : ''
      const cur = op.kind === 'budget' && op.currency ? `（幣別：${op.currency}）` : ''
      return `新增${KIND_TEXT[op.kind ?? ''] ?? ''}分類「${op.name ?? ''}」${parent}${cur}`
    }
    case 'category_rename':
      return `「${nameOf(op.id)}」改名為「${op.name ?? ''}」`
    case 'category_merge':
      return `「${nameOf(op.id)}」合併到「${nameOf(op.into)}」`
    case 'category_archive':
      return `封存「${nameOf(op.id)}」`
    case 'budget_rule_create':
      return `自 ${op.effective_from ?? ''} 起「${nameOf(op.expense_category_id)}」從「${nameOf(op.budget_id)}」預算扣款`
    case 'nutrient_target_set': {
      const n = NUTRIENTS.find((x) => x.key === op.nutrient)
      const label = n?.label ?? op.nutrient ?? ''
      const unit = n?.unit ?? ''
      const parts: string[] = []
      if (op.min != null) parts.push(`下限 ${formatNutrient(op.min)} ${unit}`)
      if (op.max != null) parts.push(`上限 ${formatNutrient(op.max)} ${unit}`)
      return parts.length ? `${label}門檻：${parts.join('、')}` : `清除${label}門檻`
    }
    case 'food_create': {
      const kind = FOOD_KIND_TEXT[op.food?.kind ?? ''] ?? ''
      const ings = (op.food?.ingredients ?? []).map((i) => `${foodNameOf(i.food_id)} ${i.quantity} ${i.unit}`)
      const detail = ings.length ? `${kind}：${ings.join('、')}` : kind
      return `新增食物「${op.food?.name ?? ''}」${detail ? `（${detail}）` : ''}`
    }
    case 'food_update':
      return `修改食物「${op.food?.name || nameOf(op.id)}」${op.from_lookup ? '（重新查詢）' : ''}`
    case 'food_archive':
      return `封存食物「${nameOf(op.id)}」`
    default:
      return op.op
  }
}

// foodUpdateIds 取出設定變更中修改過的食品（food_update）id，去除重複。
export function foodUpdateIds(settings: SettingsPayload | undefined): string[] {
  return [...new Set((settings?.ops ?? []).filter((op) => op.op === 'food_update' && op.id).map((op) => op.id!))]
}

export interface DetailLine {
  label: string
  value: string
}

type FoodFields = SettingsFood
// 食材 ID → 顯示名稱
export type FoodNameOf = (id: string) => string

const EMPTY = '—'

// 各欄位的顯示文字；full 為 true 時空值也列出（用於比對）
function fieldTexts(f: FoodFields, foodName: FoodNameOf, full: boolean): DetailLine[] {
  const lines: DetailLine[] = []
  const add = (label: string, value: string) => {
    if (value || full) lines.push({ label, value: value || EMPTY })
  }
  add('品牌', f.brand ?? '')
  if (f.base_amount != null || f.base_unit != null)
    add('基準量', `${f.base_amount ?? ''} ${f.base_unit ?? ''}`.trim())
  if (f.kind !== 'recipe')
    for (const n of NUTRIENTS)
      lines.push({ label: n.label, value: `${formatNutrient(f.nutrients?.[n.key] ?? '0')} ${n.unit}` })
  add('換算單位', (f.units ?? []).map((u) => `1 ${u.name} = ${u.amount} ${f.base_unit ?? ''}`.trim()).join('、'))
  add('食材', (f.ingredients ?? []).map((i) => `${foodName(i.food_id)} ${i.quantity} ${i.unit}`).join('、'))
  add('來源', f.source ? (SOURCE_LABEL[f.source] ?? f.source) : '')
  return lines
}

const idName: FoodNameOf = (id) => id

// 新增食品：列出品牌、基準量、九種營養素、換算單位、組合的食材與來源
export function foodCreateDetail(food: FoodInput | SettingsFood, foodName: FoodNameOf = idName): DetailLine[] {
  return fieldTexts(food, foodName, false)
}

// 修改食品（結構化）：後端整筆取代，依後端實際會存的值比對，只列有變動的欄位
export function foodUpdateChanges(
  current: Food,
  next: FoodInput | SettingsFood,
  fromLookup = false,
  foodName: FoodNameOf = idName,
): DiffPart[] {
  const kind = next.kind === 'packaged' || next.kind === 'dish' ? 'food' : (next.kind ?? current.kind)
  const stored: FoodFields = {
    kind,
    brand: (next.brand ?? '').trim(),
    base_amount: next.base_amount ?? current.base_amount,
    base_unit: next.base_unit ?? current.base_unit,
    nutrients: Object.fromEntries(NUTRIENTS.map((n) => [n.key, next.nutrients?.[n.key] ?? '0'])),
    units: next.units ?? [],
    ingredients: next.ingredients ?? [],
    source: fromLookup ? (next.source ?? current.source) : 'user',
  }
  const old: FoodFields = {
    ...current,
    ingredients: current.ingredients,
  }
  const names = (id: string) => current.ingredients.find((i) => i.food_id === id)?.name ?? foodName(id)
  const before = new Map(fieldTexts(old, names, true).map((l) => [l.label, l.value]))
  const after = new Map(fieldTexts(stored, foodName, true).map((l) => [l.label, l.value]))
  const out: DiffPart[] = []
  const nextName = (next.name ?? '').trim() || current.name
  if (nextName !== current.name) out.push({ label: '名稱', from: current.name, to: nextName })
  for (const label of new Set([...before.keys(), ...after.keys()])) {
    const b = before.get(label) ?? EMPTY
    const a = after.get(label) ?? EMPTY
    if (a !== b) out.push({ label, from: b, to: a })
  }
  return out
}

// 修改食品的文字版：value 為「舊值 → 新值」；current 為 null 時等同新增
export function foodUpdateDiff(
  current: Food | null,
  next: FoodInput | SettingsFood,
  fromLookup = false,
  foodName: FoodNameOf = idName,
): DetailLine[] {
  if (!current) return foodCreateDetail(next, foodName)
  return foodUpdateChanges(current, next, fromLookup, foodName).map((d) => ({ label: d.label, value: `${d.from} → ${d.to}` }))
}
