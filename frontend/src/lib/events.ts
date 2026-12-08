import type { FoodInput, MealComponent, MealEntry, Nutrients } from './diet'

// 草稿中（或讀回）的一筆飲食紀錄；MealEntry 也符合這個形狀
export type DietEntry = Pick<MealEntry, 'eaten_at' | 'meal_tag' | 'name' | 'food_id' | 'quantity' | 'unit' | 'nutrients' | 'source' | 'note'> & {
  id?: string
  food_ref?: string | null
  food_name?: string | null
  // 引用食品的來源（僅供顯示；修改提案的 current／before 附上）
  food_owner?: 'me' | 'tfda' | null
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
  kind: 'general' | 'salary' | 'amendment' | 'snapshot_revision' | 'meal' | 'meal_amendment' | 'batch_edit' | string
  status: 'draft' | 'confirmed' | 'discarded' | string
  occurred_on: string
  note: string
  source?: unknown
  payload?: P
}

// 批次修改（kind batch_edit）的變更：至少一項，同一標籤不可同時加上與移除
export interface BatchChanges {
  category_id?: string
  add_tag_ids?: string[]
  remove_tag_ids?: string[]
}

// 批次修改讀回的每一列：明細目前的內容、能否套用與原因（只有草稿檢查）；
// 已確認時勾選的列另附修改前後內容（修改紀錄的格式）
export interface BatchRow {
  line_id: string
  selected: boolean
  occurred_on: string
  merchant: string
  item: string
  note: string
  amount: string
  currency: string
  // 找不到的明細（已刪除）沒有
  category_id?: string
  tag_ids: string[]
  applicable: boolean
  reason?: string
  before?: Record<string, unknown>
  after?: Record<string, unknown>
}

// GET /v1/events/{id} 的 payload.finance（批次修改）
export interface BatchView {
  target: string
  changes: BatchChanges
  rows: BatchRow[]
}

// PUT /v1/events/{id} 送回的 payload.finance（批次修改）
export interface BatchInput {
  target: string
  changes: BatchChanges
  candidates: { line_id: string; selected: boolean }[]
}
