export const FOOD_KINDS = [
  { key: 'food', label: '食品' },
  { key: 'recipe', label: '組合' },
] as const

export { FOOD_KIND_TEXT } from './diet'

export const SOURCE_LABEL: Record<string, string> = {
  label: '營養標示',
  official: '品牌官網',
  database: '公開資料庫',
  estimate: '估算',
  user: '使用者修正',
  tfda: '衛福部',
  breakdown: '拆解',
}

// 食品列表的來源標籤（不含「全部」）；web 為網路查詢（品牌官網、公開資料庫）
export type FoodTag = 'web' | 'label' | 'estimate' | 'user' | 'tfda' | 'recipe'
export const FOOD_TAGS: readonly { key: FoodTag; label: string }[] = [
  { key: 'web', label: '網路搜尋' },
  { key: 'label', label: '營養標示' },
  { key: 'estimate', label: '模型估算' },
  { key: 'user', label: '使用者修正' },
  { key: 'tfda', label: '衛福部' },
  { key: 'recipe', label: '組合' },
]
export const isFoodTag = (v: unknown): v is FoodTag => FOOD_TAGS.some((t) => t.key === v)
