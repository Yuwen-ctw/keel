import { dateTaipei } from './dates'
export const FOOD_KINDS = [
  { key: 'food', label: '食品' },
  { key: 'recipe', label: '自訂組合' },
] as const

export { FOOD_KIND_TEXT } from './diet'

export const SOURCE_LABEL: Record<string, string> = {
  label: '營養標示',
  web: '網路查詢',
  // 舊草稿可能仍是 official、database（資料庫已統一為 web）
  official: '網路查詢',
  database: '網路查詢',
  estimate: '模型估算',
  user: '自訂食品',
  tfda: '衛福部',
  breakdown: '拆解',
}

// 食品列表的來源標籤（不含「全部」）
export type FoodTag = 'web' | 'label' | 'estimate' | 'user' | 'tfda' | 'recipe'
export const FOOD_TAGS: readonly { key: FoodTag; label: string }[] = [
  { key: 'web', label: '網路查詢' },
  { key: 'label', label: '營養標示' },
  { key: 'estimate', label: '模型估算' },
  { key: 'user', label: '自訂食品' },
  { key: 'tfda', label: '衛福部' },
  { key: 'recipe', label: '自訂組合' },
]
export const isFoodTag = (v: unknown): v is FoodTag => FOOD_TAGS.some((t) => t.key === v)

const WEB_SOURCES = new Set(['web', 'official', 'database'])

// 網路查詢的查詢日期，台北時區 YYYY/MM/DD；其他來源或沒有日期回 null
export function lookedUpLabel(f: { source: string; looked_up_at: string | null }): string | null {
  if (!WEB_SOURCES.has(f.source) || !f.looked_up_at) return null
  return dateTaipei(f.looked_up_at).replaceAll('-', '/')
}

// 來源文字，網路查詢有日期時接上日期：「網路查詢 2026/12/02」
export function sourceText(f: { source: string; looked_up_at: string | null }): string {
  const d = lookedUpLabel(f)
  const label = SOURCE_LABEL[f.source] ?? f.source
  return d ? `${label} ${d}` : label
}
