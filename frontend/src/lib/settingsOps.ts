// 設定變更草稿：把後端的 op 轉成白話描述
import { formatNutrient, NUTRIENTS } from './diet'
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
  ingredients?: { food_id: string; quantity: string; unit: string }[] | null
}
export interface SettingsPayload {
  ops: SettingsOp[]
  names?: Record<string, string>
  refs?: Record<string, string>
  applied?: boolean
}

const FOOD_KIND_TEXT: Record<string, string> = { packaged: '包裝食品', recipe: '我的料理', dish: '外食' }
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

export function describeOp(op: SettingsOp, s: SettingsPayload): string {
  const nameOf = makeNameOf(s)
  // 食材 ID：ref:<代稱> 取同草稿 food_create 的名稱，其餘查 names
  const foodNameOf = (id: string): string => {
    if (id.startsWith('ref:')) {
      const f = s.ops.find((o) => o.op === 'food_create' && o.ref === id.slice(4))
      if (f?.food?.name) return f.food.name
    }
    return nameOf(id)
  }
  if (op.op.startsWith('metric_')) return '指標變更（此功能已移除）'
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
