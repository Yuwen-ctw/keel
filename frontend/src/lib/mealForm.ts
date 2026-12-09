import { fromTaipeiLocal, toTaipeiLocal } from './dates'
import {
  amendComponentInput,
  componentInput,
  foodUnitAmount,
  isPositiveDecimal,
  NUTRIENTS,
  nutrientsFor,
  scaleDecimal,
  sumComponents,
  type Food,
  type MealComponent,
  type Nutrients,
} from './diet'
import type { DietEntry, DietNewFood } from './events'

// 飲食紀錄表單的值與規則：受控欄位區（MealFields）、外框（MealForm）與彈窗共用，規則只在這裡寫一份。

// 引用中的食品：id 為食品資料庫的食品；ref 為同一張草稿 new_foods 的代稱（送出時為 food_ref: ref:<代稱>）
export interface FoodRefValue {
  id: string | null
  ref: string | null
  name: string
  // 來源未知（紀錄沒附 food_owner、食品尚未讀到）時為 null，晶片不顯示來源
  owner: 'me' | 'tfda' | 'new' | null
}

export interface MealFormValue {
  eaten_at: string // 台北本地 datetime-local
  meal_tag: string
  name: string
  quantity: string
  unit: string
  note: string
  nutrients: Nutrients
  // 拆解明細；null 表示不是拆解紀錄（含改為引用食品後）
  components: MealComponent[] | null
  food: FoodRefValue | null // 引用中的食品
  custom: boolean // 取消引用後為 true
}

// 同一張草稿的新食品（可在品名欄以 @ 引用）；food 為換算用的食品內容，缺基準量、單位或營養時為 undefined
export interface NewFoodOption {
  ref: string
  name: string
  food?: Food
}

// 草稿 new_foods → 可引用的選項；食品內容轉成與食品資料庫相同的形狀，單位選單與營養換算共用同一套函式
export function newFoodOptions(list: DietNewFood[] | undefined): NewFoodOption[] {
  return (list ?? []).map((n) => {
    const f = n.food
    const usable = !!f.base_amount && !!f.base_unit && !!f.nutrients
    return {
      ref: n.ref,
      name: f.name,
      food: usable
        ? {
            id: '',
            kind: f.kind ?? 'food',
            owner: 'me',
            name: f.name,
            aliases: '',
            category: '',
            description: '',
            brand: f.brand ?? '',
            base_amount: f.base_amount!,
            base_unit: f.base_unit!,
            nutrients: f.nutrients!,
            source: f.source ?? 'user',
            looked_up_at: f.looked_up_at ?? null,
            status: 'active',
            units: f.units ?? [],
            ingredients: [],
          }
        : undefined,
    }
  })
}

export const zeroNutrients = (): Nutrients => Object.fromEntries(NUTRIENTS.map((n) => [n.key, '0'])) as Nutrients

const REF_PREFIX = 'ref:'

export function mealFormValue(e: DietEntry): MealFormValue {
  let food: FoodRefValue | null = null
  if (e.food_id) food = { id: e.food_id, ref: null, name: e.food_name ?? '', owner: e.food_owner ?? null }
  else if (e.food_ref) {
    const ref = e.food_ref.startsWith(REF_PREFIX) ? e.food_ref.slice(REF_PREFIX.length) : e.food_ref
    food = { id: null, ref, name: e.food_name ?? '', owner: 'new' }
  }
  return {
    eaten_at: toTaipeiLocal(e.eaten_at),
    meal_tag: e.meal_tag ?? '',
    name: e.name,
    quantity: e.quantity ?? '',
    unit: e.unit ?? '',
    note: e.note ?? '',
    nutrients: { ...e.nutrients },
    components: e.components?.length ? [...e.components] : null,
    food,
    custom: false,
  }
}

// 新紀錄：時間、餐別沿用最後一筆；沒有其他紀錄時為現在、未指定
export function blankMealForm(siblings: MealFormValue[]): MealFormValue {
  const last = siblings[siblings.length - 1]
  return {
    eaten_at: last?.eaten_at ?? toTaipeiLocal(new Date().toISOString()),
    meal_tag: last?.meal_tag ?? '',
    name: '',
    quantity: '',
    unit: '',
    note: '',
    nutrients: zeroNutrients(),
    components: null,
    food: null,
    custom: false,
  }
}

// 表單還不能儲存的原因（品名欄、明細編輯器回報）
export const PENDING_REF_MESSAGE = '請先確認是否改為引用食品'
export const COMPONENTS_INVALID_MESSAGE = '明細尚未完成，請先修正'

// 營養素依食品鎖定（引用中）
export const isRefLocked = (v: MealFormValue): boolean => !!v.food

// 改為引用食品：原單位不在食品的單位中時，數量與單位改為食品基準量；營養依食品換算。
// 拆解紀錄改為引用時明細移除（送出時依目標是否有明細補 components: []）。
// 沒有食品內容（同草稿的新食品）時份量不變，營養由後端換算。
export function refFood(v: MealFormValue, ref: FoodRefValue, food?: Food): MealFormValue {
  const next: MealFormValue = {
    ...v,
    food: { id: ref.id, ref: ref.ref, name: ref.name, owner: ref.owner },
    custom: false,
    components: null,
  }
  if (!food) return next
  if (foodUnitAmount(food, v.unit.trim()) === null) {
    next.quantity = food.base_amount
    next.unit = food.base_unit
  }
  next.nutrients = nutrientsFor(food, next.quantity.trim(), next.unit) ?? zeroNutrients()
  return next
}

// 取消引用：營養保留目前換算出的值、改為可編輯，來源改為自訂
export function unrefFood(v: MealFormValue): MealFormValue {
  return { ...v, food: null, custom: true }
}

export const COMPONENTS_EMPTY_MESSAGE = '至少要有一項明細'

// 切到明細：已有營養（或引用中）時目前內容成為第一項，否則明細從空的開始；紀錄本身改為不引用。
// 引用食品資料庫的食品時第一項關聯該食品；同一張草稿的新食品無法關聯，以目前的營養成為一般項目。
// food 為引用中食品的內容（取來源用），沒有時來源為自訂。
export function toComponents(v: MealFormValue, food?: Food | null): MealFormValue {
  const hasValue = NUTRIENTS.some((n) => {
    const s = v.nutrients[n.key].trim()
    return s !== '' && Number(s) !== 0
  })
  const next: MealFormValue = { ...v, components: [], food: null, custom: false }
  if (!v.food && !hasValue) return next
  const linked = v.food?.id ? v.food : null
  let quantity = v.quantity.trim() || '1'
  let unit = v.unit.trim() || '份'
  let nutrients = trimmedNutrients(v)
  // 關聯食品且有食品內容時，用量要是食品能換算的：份量不合法就改用食品基準量，營養依食品換算（與後端重算一致）
  if (linked && food) {
    const q = v.quantity.trim()
    if (!isPositiveDecimal(q) || foodUnitAmount(food, v.unit.trim()) === null) {
      quantity = food.base_amount
      unit = food.base_unit
    } else {
      quantity = q
      unit = v.unit.trim()
    }
    nutrients = nutrientsFor(food, quantity, unit) ?? nutrients
  }
  next.components = [
    {
      name: v.food?.name || v.name.trim() || '未命名',
      food_id: linked?.id ?? null,
      food_name: linked?.name ?? null,
      owner: linked && linked.owner !== 'new' ? linked.owner : null,
      quantity,
      unit,
      nutrients,
      // 關聯食品但內容還沒讀到時來源留空，由後端沿用食品的來源
      source: linked ? (food?.source ?? '') : 'user',
    },
  ]
  return next
}

// 切回營養素：營養為明細合計、可直接修改；custom 讓送出時一定帶營養（拆解紀錄改為直接營養時後端要求）
export function toNutrients(v: MealFormValue): MealFormValue {
  return { ...v, components: null, nutrients: sumComponents(v.components ?? []), custom: true }
}

// 改數量或單位：引用中且有食品內容時營養依食品即時換算（份量格式不符或沒有這個單位時為 0）
export function withAmount(v: MealFormValue, patch: { quantity?: string; unit?: string }, food?: Food | null): MealFormValue {
  const next = { ...v, ...patch }
  if (next.food && food && next.components === null) next.nutrients = nutrientsFor(food, next.quantity.trim(), next.unit) ?? zeroNutrients()
  return next
}

// 明細依新舊份量等比例換算（與後端修改提案規則相同）
export function scaleComponents(list: MealComponent[], quantity: string, old: string): MealComponent[] {
  return list.map((c) => ({
    ...c,
    quantity: scaleDecimal(c.quantity, quantity, old),
    nutrients: Object.fromEntries(NUTRIENTS.map((n) => [n.key, scaleDecimal(c.nutrients[n.key], quantity, old)])) as Nutrients,
  }))
}

export function trimmedNutrients(v: MealFormValue): Nutrients {
  return Object.fromEntries(NUTRIENTS.map((n) => [n.key, v.nutrients[n.key].trim() || '0'])) as Nutrients
}

// 營養素是否被手動改過：以初始內容為準（修改提案中，預覽因份量換算出的差異不算手動修改）
function nutrientsChanged(v: MealFormValue, init: DietEntry): boolean {
  return NUTRIENTS.some((n) => v.nutrients[n.key].trim() !== String(init.nutrients[n.key]))
}

const inputsOf = (list: MealComponent[]) => list.map(componentInput)
function componentsChanged(list: MealComponent[], base: DietEntry): boolean {
  return JSON.stringify(inputsOf(list)) !== JSON.stringify(inputsOf(base.components ?? []))
}

// 驗證：new 為手動新增、draft 為草稿中的一筆、change 為已確認紀錄的修改與修改提案（base 為比較基準）。
// 明細列的錯誤由明細編輯器自己判斷，不在這裡
export function validateMealForm(v: MealFormValue, mode: 'new' | 'draft' | 'change', base: DietEntry | null): Record<string, string> {
  const errors: Record<string, string> = {}
  if (v.name.trim() === '') errors.name = '請輸入品名'
  if (v.eaten_at === '') errors.eaten_at = '請選擇時間'
  const locked = isRefLocked(v)
  // 新增與草稿中引用食品時，後端依數量與單位換算營養，兩者必填
  if (mode === 'new' || (mode === 'draft' && locked)) {
    const q = v.quantity.trim()
    if (locked && q === '') errors.quantity = '請輸入數量'
    else if (q !== '' && !isPositiveDecimal(q)) errors.quantity = '數量必須是正數'
    if (locked && v.unit.trim() === '') errors.unit = '請輸入單位'
  } else if (mode === 'change' && base) {
    // 已入帳紀錄的修改不能把份量或單位清空（後端只允許清空餐別與備註）
    if (base.quantity && v.quantity.trim() === '') errors.quantity = '請輸入數量'
    if (base.unit && v.unit.trim() === '') errors.unit = '請輸入單位'
  }
  if (v.components !== null && v.components.length === 0) errors.components = COMPONENTS_EMPTY_MESSAGE
  return errors
}

// 手動新增的紀錄：有明細時送明細（營養與來源由後端依明細決定）；引用時送 food_id、數量、單位（營養由後端換算）；
// 否則送營養與 source user
export function newEntryFromForm(v: MealFormValue): Record<string, unknown> {
  const entry: Record<string, unknown> = {
    eaten_at: fromTaipeiLocal(v.eaten_at),
    meal_tag: v.meal_tag || null,
    name: v.name.trim(),
  }
  if (v.components !== null) {
    Object.assign(entry, {
      food_id: null,
      quantity: v.quantity.trim() || null,
      unit: v.unit.trim() || null,
      components: v.components.map(componentInput),
    })
  } else if (v.food?.id) {
    Object.assign(entry, { food_id: v.food.id, quantity: v.quantity.trim(), unit: v.unit.trim() })
  } else {
    Object.assign(entry, {
      food_id: null,
      quantity: v.quantity.trim() || null,
      unit: v.unit.trim() || null,
      nutrients: trimmedNutrients(v),
      source: 'user',
    })
  }
  entry.note = v.note
  return entry
}

// 草稿中的一筆：引用送 food_id／food_ref，營養由後端換算；取消引用或手改營養時清掉引用、送營養與 source user
export function draftEntryFromForm(v: MealFormValue, base: DietEntry): DietEntry {
  const { components: _c, ...rest } = base
  const edited: DietEntry = {
    ...rest,
    eaten_at: fromTaipeiLocal(v.eaten_at),
    meal_tag: v.meal_tag || null,
    name: v.name.trim(),
    quantity: v.quantity.trim() || null,
    unit: v.unit.trim() || null,
    note: v.note,
  }
  if (v.components !== null) {
    edited.components = v.components
  } else if (v.food) {
    edited.food_id = v.food.id
    edited.food_ref = v.food.ref ? REF_PREFIX + v.food.ref : null
    edited.food_name = v.food.name || null
  } else if (v.custom || nutrientsChanged(v, base)) {
    edited.nutrients = trimmedNutrients(v)
    edited.food_id = null
    edited.food_ref = null
    edited.source = 'user'
  } else if (
    !base.food_id &&
    !base.food_ref &&
    base.quantity &&
    edited.quantity &&
    edited.quantity !== base.quantity &&
    edited.unit === base.unit
  ) {
    // 沒有引用食物、未手動改營養素、單位不變：營養素依新舊份量等比例換算（與後端修改提案規則相同）
    const q = edited.quantity
    const old = base.quantity
    edited.nutrients = Object.fromEntries(
      NUTRIENTS.map((n) => [n.key, scaleDecimal(String(base.nutrients[n.key]), q, old)]),
    ) as Nutrients
  }
  return edited
}

// 與 base 比較，組出飲食修改的 set（已確認紀錄的修改與修改提案共用）。
// init 為表單的初始內容（修改提案為套用提案後的預覽），用來判斷營養素是否手動改過；
// originalSet 為修改提案這一項原本的 set，其中的 nutrients、components: []、eaten_at 不因表單沒動而遺失。
export function buildMealSet(
  v: MealFormValue,
  base: DietEntry,
  init: DietEntry,
  originalSet?: Record<string, unknown>,
): Record<string, unknown> {
  const set: Record<string, unknown> = {}
  const when = fromTaipeiLocal(v.eaten_at)
  if (toTaipeiLocal(when) !== toTaipeiLocal(base.eaten_at)) set.eaten_at = when
  if ((v.meal_tag || null) !== base.meal_tag) set.meal_tag = v.meal_tag || null
  if (v.name.trim() !== base.name) set.name = v.name.trim()
  if ((v.quantity.trim() || null) !== base.quantity) set.quantity = v.quantity.trim() || null
  if ((v.unit.trim() || null) !== base.unit) set.unit = v.unit.trim() || null
  if (v.note !== (base.note ?? '')) set.note = v.note
  // 引用的食品改變（換引用或取消引用）時才放 food_id
  const foodId = v.food?.id ?? null
  if (foodId !== (base.food_id ?? null)) set.food_id = foodId
  const hasComponents = v.components !== null
  const locked = isRefLocked(v)
  if (v.components !== null) {
    // 送出已換算好的整份明細（含份量變動造成的換算），畫面與後端結果一致
    if (componentsChanged(v.components, base)) set.components = v.components.map(amendComponentInput)
  } else if (!locked && (v.custom || nutrientsChanged(v, init))) set.nutrients = trimmedNutrients(v)
  // 有明細的紀錄改為引用食品（或引用後再取消）時，後端要求同時指定空陣列的 components
  if (!hasComponents && base.components?.length) set.components = []
  if (originalSet) {
    if (!hasComponents && !locked) {
      if (originalSet.nutrients !== undefined) set.nutrients = trimmedNutrients(v)
      // 有明細的紀錄改為直接營養時，後端要求同時指定空陣列的 components
      if (Array.isArray(originalSet.components) && originalSet.components.length === 0) set.components = []
    }
    if (originalSet.eaten_at !== undefined && toTaipeiLocal(when) === toTaipeiLocal(init.eaten_at)) set.eaten_at = originalSet.eaten_at
  }
  return set
}

// 表單值以飲食紀錄的形狀呈現：欄位區以飲食紀錄定義的欄位文字比對原值（不送出，營養與引用照表單）
export function mealFormView(v: MealFormValue): DietEntry {
  return {
    eaten_at: v.eaten_at ? fromTaipeiLocal(v.eaten_at) : '',
    meal_tag: v.meal_tag || null,
    name: v.name.trim(),
    quantity: v.quantity.trim() || null,
    unit: v.unit.trim() || null,
    nutrients: v.nutrients,
    source: 'user', // 營養來源不在表單上，不比對
    note: v.note,
    food_id: v.food?.id ?? null,
    food_ref: v.food?.ref ? REF_PREFIX + v.food.ref : null,
    food_name: v.food?.name || null,
    ...(v.components ? { components: v.components } : {}),
  }
}
