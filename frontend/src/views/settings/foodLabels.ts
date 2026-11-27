export const FOOD_KINDS = [
  { key: 'packaged', label: '包裝食品' },
  { key: 'recipe', label: '我的料理' },
  { key: 'dish', label: '外食' },
] as const

export const SOURCE_LABEL: Record<string, string> = {
  label: '營養標示',
  official: '品牌官網',
  database: '公開資料庫',
  estimate: '估算',
  user: '使用者修正',
}
