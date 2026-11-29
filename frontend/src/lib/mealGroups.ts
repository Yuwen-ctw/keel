import { MEAL_TAG_LABEL, sumNutrients, type MealEntry, type Nutrients } from './diet'

export type MealGroupKey = 'breakfast' | 'lunch' | 'dinner' | 'snack' | 'none'
export const MEAL_GROUP_ORDER: MealGroupKey[] = ['breakfast', 'lunch', 'dinner', 'snack', 'none']
export const MEAL_GROUP_LABEL: Record<MealGroupKey, string> = {
  breakfast: MEAL_TAG_LABEL.breakfast,
  lunch: MEAL_TAG_LABEL.lunch,
  dinner: MEAL_TAG_LABEL.dinner,
  snack: MEAL_TAG_LABEL.snack,
  none: '未指定',
}

const REAL_TAGS = new Set<string>(['breakfast', 'lunch', 'dinner', 'snack'])

export interface MealGroup {
  key: MealGroupKey
  label: string
  entries: MealEntry[]
  total: Nutrients
}

const keyOf = (tag: string | null): MealGroupKey =>
  tag !== null && REAL_TAGS.has(tag) ? (tag as MealGroupKey) : 'none'

// 草稿尚未入帳，不計入合計
const counted = (list: MealEntry[]) => sumNutrients(list.filter((e) => e.event_status !== 'draft').map((e) => e.nutrients))

// 依餐別分組（固定順序、只回傳有紀錄的組），組內依 eaten_at 排序；回傳各組與當日合計
export function groupMeals(entries: MealEntry[]): { groups: MealGroup[]; total: Nutrients } {
  const sorted = [...entries].sort((a, b) => (a.eaten_at < b.eaten_at ? -1 : a.eaten_at > b.eaten_at ? 1 : 0))
  const groups = MEAL_GROUP_ORDER.map((key) => {
    const list = sorted.filter((e) => keyOf(e.meal_tag) === key)
    return { key, label: MEAL_GROUP_LABEL[key], entries: list, total: counted(list) }
  }).filter((g) => g.entries.length > 0)
  return { groups, total: counted(sorted) }
}
