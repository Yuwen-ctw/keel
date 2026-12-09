import type { DietNewFood } from '../events'
import { LINE_KINDS } from '../financeLines'
import type { MealFormValue } from '../mealForm'
import { baseDef, FINANCE_KIND_OF } from './defs'
import type { EventAdapter, SheetEntry } from './events'
import { fieldTextDiffers } from './format'
import type { ItemCtx, ItemDef, ItemKind } from './types'

// 修改彈窗的狀態（純函式）：每個函式回傳新的狀態，不改動傳入的物件。
// 錯誤以項目 id 為鍵，值為「欄位鍵 → 訊息」；欄位鍵 '' 是項目層級的訊息（後端錯誤只指到項目、沒有欄位時），
// 事件日期的錯誤放在 DATE_ID（與轉接器 locate 對 occurred_on 回的 id 相同）

type AnyEvent = Parameters<EventAdapter['entries']>[0]
type Errors = Map<number, Record<string, string>>

export const DATE_ID = -1

export interface SheetState {
  entries: SheetEntry[]
  current: number // 目前項目的 id
  date: string | null // 事件日期（記帳、薪資）；沒有事件欄位的種類為 null
  errors: Errors
  general: string // 找不到對應欄位的錯誤，顯示在頁尾上方
  // 下一個新增項目的 id：只增不減，移除的新項目的 id 不再使用（彈窗以 id 保留各項目的表單）
  nextId: number
}

// 開啟時依目錄正規化一次（見 normalizeUntouched），沒動任何欄位不算未儲存
export function initSheet(adapter: EventAdapter, ev: AnyEvent, startIndex: number, ctx: ItemCtx): SheetState {
  const entries = adapter.entries(ev)
  const s: SheetState = {
    entries,
    current: (entries[startIndex] ?? entries[0])?.id ?? 0,
    date: adapter.hasDate ? ev.occurred_on : null,
    errors: new Map(),
    general: '',
    nextId: Math.max(-1, ...entries.map((e) => e.id)) + 1,
  }
  return normalizeUntouched(s, ctx)
}

const isNew = (e: SheetEntry): boolean => e.source === null
const raw = (v: unknown): string => JSON.stringify(v)

// 新增、移除，或值與開啟時的值以欄位文字比對不同（與欄位區的原值標示用同一個比對）。
// 只在沒有顯示的地方不同（前後空白、內部旗標）不算修改；名稱讀取中時改比對整個值
export function isDirty(e: SheetEntry, def: ItemDef, ctx: ItemCtx): boolean {
  if (isNew(e) || e.removed) return true
  if (e.value === null || e.initial === null) return false // 作廢、找不到目標：沒有表單
  const view = def.view ?? ((x: unknown) => x)
  const now = view(e.value)
  const before = view(e.initial)
  const rawDiffers = () => raw(e.value) !== raw(e.initial)
  // 沒有欄位文字可比對的種類（新增、合併、封存分類，封存食品）改比對值本身
  if (def.fields.length === 0) return rawDiffers()
  return def.fields.some((f) => fieldTextDiffers(f, now, before, ctx, rawDiffers))
}

// 「儲存 n 項變更」的 n
export function dirtyCount(s: SheetState, ctx: ItemCtx): number {
  return s.entries.filter((e) => isDirty(e, baseDef(e.kind), ctx)).length
}

// 以定義的 normalize 正規化表單值（例如收入幣別跟著帳戶，與欄位區相同的規則）：
// 還沒修改的項目（兩邊正規化後比對）value 與 initial 一起正規化，開啟彈窗不會因此出現未儲存；已修改的只正規化 value。
// 開啟時呼叫一次；目錄較晚載入時由彈窗再呼叫
export function normalizeUntouched(s: SheetState, ctx: ItemCtx): SheetState {
  let changed = false
  const entries = s.entries.map((e) => {
    const def = baseDef(e.kind)
    // 修改提案（有 editable）不正規化：幣別等不可修改，set 不應因此多出欄位
    if (!def.normalize || e.value === null || e.editable) return e
    const value = def.normalize(e.value, ctx)
    const rebased = e.initial === null ? null : def.normalize(e.initial, ctx)
    // 以兩邊正規化後的值判斷是否修改過，與欄位區是否已先送出正規化的值無關
    const touched = isDirty({ ...e, value, initial: rebased }, def, ctx)
    const initial = touched ? e.initial : rebased
    if (value === e.value && initial === e.initial) return e
    changed = true
    return { ...e, value, initial }
  })
  return changed ? { ...s, entries } : s
}

// 不含已移除
export function visibleEntries(s: SheetState): SheetEntry[] {
  return s.entries.filter((e) => !e.removed)
}

export function selectEntry(s: SheetState, id: number): SheetState {
  return { ...s, current: id }
}

// 欄位區送出的新值：值原樣存入（不複製，欄位區以物件身分判斷是不是自己送出的值）；
// 這一項的錯誤清除（改過之後舊的錯誤不再準確，儲存時重新驗證）。
// 新食品改名時，以 food_ref 引用它、且品名或引用名稱仍是舊名稱的飲食紀錄一併改名
export function updateEntry(s: SheetState, id: number, value: unknown): SheetState {
  const prev = s.entries.find((e) => e.id === id)
  const rename = prev?.kind === 'new_food' ? newFoodRename(prev.value as DietNewFood, value as DietNewFood) : null
  const entries = s.entries.map((e) => {
    if (e.id === id) return { ...e, value }
    if (rename && e.kind === 'meal_entry' && e.value) return { ...e, value: renameRef(e.value as MealFormValue, rename) }
    return e
  })
  let errors = s.errors
  if (errors.has(id)) {
    errors = new Map(errors)
    errors.delete(id)
  }
  return { ...s, entries, errors }
}

interface Rename {
  ref: string
  from: string
  to: string
}
function newFoodRename(before: DietNewFood | null, after: DietNewFood | null): Rename | null {
  const from = before?.food?.name
  const to = after?.food?.name
  return after?.ref && from !== undefined && to !== undefined && from !== to ? { ref: after.ref, from, to } : null
}
function renameRef(v: MealFormValue, r: Rename): MealFormValue {
  if (v.food?.ref !== r.ref) return v
  const name = v.name === r.from ? r.to : v.name
  const food = v.food.name === r.from ? { ...v.food, name: r.to } : v.food
  return name === v.name && food === v.food ? v : { ...v, name, food }
}

// 項目在內容中的順序：記帳依「支出、收入、預算異動、轉移、餘額、投資交易」，飲食紀錄在新食品之前
const KIND_ORDER: ItemKind[] = [...LINE_KINDS.map((g) => FINANCE_KIND_OF[g]), 'meal_entry', 'new_food']
const rank = (k: ItemKind): number => {
  const i = KIND_ORDER.indexOf(k)
  return i < 0 ? KIND_ORDER.length : i
}

// 以該種類的 blank() 新增（同種類的其他項目為 siblings，飲食紀錄沿用最後一筆的時間與餐別），
// 插在同種類末端（沒有同種類時依種類順序）並切過去
export function addEntry(s: SheetState, kind: ItemKind, ctx: ItemCtx): SheetState {
  const def = baseDef(kind)
  const siblings = visibleEntries(s).filter((e) => e.kind === kind).map((e) => e.value)
  const id = s.nextId
  const added: SheetEntry = { id, kind, value: def.blank?.(ctx, siblings) ?? {}, initial: null, removed: false, source: null }
  let at = 0
  s.entries.forEach((e, i) => {
    if (rank(e.kind) <= rank(kind)) at = i + 1
  })
  return { ...s, entries: [...s.entries.slice(0, at), added, ...s.entries.slice(at)], current: id, nextId: id + 1 }
}

// 剩一項時不動（事件至少要有一項）；新項目直接刪除，既有項目標 removed（儲存時才生效）。
// 之後切到下一項，沒有下一項時切到前一項。skip：不列在項目列的項目（範本的扣款餘額），不算一項也不會切過去
export function removeCurrent(s: SheetState, skip?: number | null): SheetState {
  const visible = visibleEntries(s).filter((e) => e.id !== skip)
  const pos = visible.findIndex((e) => e.id === s.current)
  if (visible.length <= 1 || pos < 0) return s
  const target = visible[pos]
  const next = visible[pos + 1] ?? visible[pos - 1]
  const entries = isNew(target)
    ? s.entries.filter((e) => e.id !== target.id)
    : s.entries.map((e) => (e.id === target.id ? { ...e, removed: true } : e))
  const errors = new Map(s.errors)
  errors.delete(target.id)
  return { ...s, entries, current: next.id, errors }
}

// 儲存前驗證所有未移除的項目（作廢、找不到目標的項目沒有表單，不驗證；項目有 editable 時只驗證這些欄位）。
// extra：欄位區自己回報的錯誤（例如品名欄的食品尚未選定），以項目 id 為鍵，一併納入。
// skip：不驗證的項目（範本的扣款餘額：帳戶由選單選、增減由支出金額產生）。
// emptyChange：修改提案的項目相對原紀錄沒有要修改的欄位（由轉接器以送出時相同的規則算出 set），以項目層級錯誤要求移除。
// 錯誤整份取代先前的錯誤（含後端錯誤）；有錯時 current 切到第一個有錯的項目
export const EMPTY_CHANGE_MSG = '這一項沒有要修改的欄位，請移除這一項'
export function validateAll(
  s: SheetState,
  ctx: ItemCtx,
  extra: Errors = new Map(),
  skip?: number | null,
  emptyChange?: (e: SheetEntry) => boolean,
): SheetState {
  const errors: Errors = new Map()
  if (s.date === '') errors.set(DATE_ID, { occurred_on: '請選擇日期' })
  for (const e of visibleEntries(s)) {
    if (e.id === skip) continue
    const own = e.void || e.value === null ? {} : { ...baseDef(e.kind).validate?.(e.value, ctx, e.target) }
    // 記帳修改提案只驗證可修改的欄位，帳戶等唯讀欄位的錯誤不算
    if (e.editable) for (const k of Object.keys(own)) if (!e.editable.includes(k)) delete own[k]
    if (Object.keys(own).length === 0 && emptyChange?.(e)) own[''] = EMPTY_CHANGE_MSG
    const all = { ...own, ...extra.get(e.id) }
    if (Object.keys(all).length) errors.set(e.id, all)
  }
  const first = visibleEntries(s).find((e) => errors.has(e.id))
  return { ...s, errors, general: '', current: first?.id ?? s.current }
}

// 後端回的欄位錯誤：依轉接器找到項目與欄位，切到該項目；occurred_on 歸到事件日期；
// 只指到項目的路徑以欄位鍵 '' 記錄；找不到對應時放在 general
export function applyServerError(s: SheetState, adapter: EventAdapter, field: string, message: string): SheetState {
  const loc = adapter.locate(field, s.entries)
  if (!loc) return { ...s, general: message }
  const errors = new Map(s.errors)
  errors.set(loc.id, { ...errors.get(loc.id), [loc.field]: message })
  return { ...s, errors, current: loc.id === DATE_ID ? s.current : loc.id }
}
