import type { FoodInput, MealComponent, MealEntry, Nutrients } from './diet'

// 草稿中（或讀回）的一筆飲食紀錄；MealEntry 也符合這個形狀
export type DietEntry = Pick<MealEntry, 'eaten_at' | 'meal_tag' | 'name' | 'food_id' | 'quantity' | 'unit' | 'nutrients' | 'source' | 'note'> & {
  id?: string
  food_ref?: string | null
  food_name?: string | null
  components?: MealComponent[]
}

export interface DietNewFood {
  ref: string
  save: boolean
  food: Pick<FoodInput, 'name' | 'brand'> & Partial<FoodInput>
}

export interface DietAmendment {
  target_id: string
  set?: Record<string, unknown>
  void?: boolean
  current?: DietSnapshot
  preview?: DietSnapshot
  before?: DietSnapshot
}

// 修改提案前後內容的快照
export interface DietSnapshot {
  eaten_at?: string
  meal_tag?: string | null
  name?: string
  quantity?: string | null
  unit?: string | null
  nutrients?: Nutrients
  note?: string | null
  components?: MealComponent[]
  [k: string]: unknown
}

export interface DietPayload {
  entries?: DietEntry[]
  new_foods?: DietNewFood[]
  amendments?: DietAmendment[]
}

// GET /v1/events/{id} 回傳的事件；P 為 payload 的型別（預設只認得飲食）
export interface EventDoc<P = Record<string, unknown> & { diet?: DietPayload }> {
  id: string
  kind: 'general' | 'salary' | 'amendment' | 'snapshot_revision' | 'meal' | 'meal_amendment' | string
  status: 'draft' | 'confirmed' | 'discarded' | string
  occurred_on: string
  note: string
  source?: unknown
  payload?: P
}
