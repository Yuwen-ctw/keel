import { dateTaipei, timeTaipei, toTaipeiLocal } from '../dates'
import { FOOD_KIND_TEXT, MEAL_TAG_LABEL, NUTRIENTS, formatNutrient, type MealComponent } from '../diet'
import type { DietEntry, DietNewFood } from '../events'
import { SOURCE_LABEL } from '../foodLabels'
import { blankMealForm, mealFormView, validateMealForm, type MealFormValue } from '../mealForm'
import { foodCreateDetail, type SettingsFood } from '../settingsOps'
import { FAILED_TEXT, LOADING_TEXT } from './format'
import type { FieldSpec, ItemCtx, ItemDef, MetaPart, RowView } from './types'

const DASH = '—'
const empty = (v: unknown): boolean => v === null || v === undefined || v === ''

// 營養來源標示的文字：與食品資料庫的來源標籤相同，只有「自訂食品」在這裡簡稱「自訂」
const BADGE_TEXT: Record<string, string> = { ...SOURCE_LABEL, user: '自訂' }

// 食品名稱：載入中「…」、讀取失敗「（無法讀取）」
export function foodNameText(ctx: ItemCtx, id: string): string {
  const f = ctx.food(id)
  return f === undefined ? LOADING_TEXT : f === null ? FAILED_TEXT : f.name
}

// 引用食品的名稱：草稿與已確認的紀錄附 food_name；沒有時查食品快取
function refName(e: Pick<DietEntry, 'food_id' | 'food_name'>, ctx: ItemCtx): string {
  if (e.food_name) return e.food_name
  return e.food_id ? foodNameText(ctx, e.food_id) : ''
}

// 營養來源標示：引用食品為「引用 名稱」（藍）；引用同草稿的新食品加「（新食品）」；
// 其餘依來源；模型估算用警示色，讓使用者知道這筆數字是推估的
export function sourceBadge(e: DietEntry, ctx: ItemCtx): MetaPart {
  if (e.food_id) return { text: `引用 ${refName(e, ctx)}`, tone: 'info' }
  if (e.food_ref) return { text: `引用 ${e.food_name ?? ''}（新食品）`, tone: 'info' }
  const text = BADGE_TEXT[e.source] ?? e.source ?? ''
  return e.source === 'estimate' ? { text, tone: 'warn' } : { text }
}

export const quantityText = (e: { quantity?: string | null; unit?: string | null }): string =>
  empty(e.quantity) ? '' : `${e.quantity}${e.unit ? ' ' + e.unit : ''}`

const kcal = (v: string | undefined): string => `${formatNutrient(v ?? '0')} kcal`
const nutrientText = (e: Pick<DietEntry, 'nutrients'>, key: (typeof NUTRIENTS)[number]['key'], unit: string): string =>
  `${formatNutrient(e.nutrients?.[key] ?? '0')} ${unit}`

// 組成明細：品名 用量 單位 熱量
const componentText = (c: MealComponent): string => `${c.name} ${c.quantity} ${c.unit} ${kcal(c.nutrients?.energy)}`

function field<T>(key: string, label: string, text: FieldSpec<T>['text'], show?: FieldSpec<T>['show']): FieldSpec<T> {
  return { key, label, text, show }
}

// 飲食紀錄的列；showTime 為 false 時餐別前不放時間（修改提案列首的粗體日期已含時間）
export function mealRow(e: DietEntry, ctx: ItemCtx, showTime: boolean): RowView {
  const when = [showTime && e.eaten_at ? timeTaipei(e.eaten_at) : '', e.meal_tag ? (MEAL_TAG_LABEL[e.meal_tag] ?? e.meal_tag) : '']
    .filter(Boolean)
    .join(' ')
  const badge = sourceBadge(e, ctx)
  return {
    label: '飲食',
    main: [e.name, quantityText(e)].filter(Boolean).join(' '),
    amount: { text: kcal(e.nutrients?.energy) },
    meta: [...(when ? [{ text: when }] : []), { text: `蛋白質 ${nutrientText(e, 'protein', 'g')}` }, ...(badge.text ? [badge] : [])],
    diffs: [],
  }
}

// 表單值為 MealFormValue：欄位文字以 mealFormView 換成飲食紀錄比對；
// 驗證依是否為修改（有目標）分草稿與修改兩種規則；新紀錄的時間與餐別沿用最後一筆
export const mealEntryDef: ItemDef<DietEntry, MealFormValue> = {
  kind: 'meal_entry',
  label: '飲食',
  amountKey: 'energy',
  view: mealFormView,
  validate: (v, _ctx, target) => validateMealForm(v, target ? 'change' : 'draft', (target as DietEntry | undefined) ?? null),
  blank: (_ctx, siblings) => blankMealForm(siblings),
  row: (e, ctx) => mealRow(e, ctx, true),
  fields: [
    field('name', '品名', (e) => e.name || DASH),
    field('quantity', '份量', (e) => quantityText(e) || DASH),
    field('eaten_at', '時間', (e) => (e.eaten_at ? toTaipeiLocal(e.eaten_at).replace('T', ' ') : DASH)),
    field('meal_tag', '餐別', (e) => (e.meal_tag ? (MEAL_TAG_LABEL[e.meal_tag] ?? e.meal_tag) : DASH)),
    field('note', '備註', (e) => e.note || DASH),
    field(
      'food_id',
      '引用食品',
      (e, ctx) => refName(e, ctx) || (e.food_ref ? `${e.food_name ?? ''}（新食品）` : DASH),
      (e) => !!e.food_id || !!e.food_ref,
    ),
    field('source', '營養來源', (e, ctx) => sourceBadge(e, ctx).text || DASH),
    ...NUTRIENTS.map((n) => field<DietEntry>(n.key, n.label, (e) => nutrientText(e, n.key, n.unit))),
    field('components', '明細', (e) => (e.components ?? []).map(componentText).join('、') || DASH, (e) => !!e.components?.length),
  ],
}

// ---- 新食品 ----

// 食品細節欄位（品牌、基準量、營養素、換算單位、食材、來源）：沿用設定變更的 foodCreateDetail，
// 食材名稱查食品快取。pick 取出該項目的食品內容；refName 為同草稿新增食品（ref:）的名稱，沒有時也查快取
export function foodDetailFields<T>(
  pick: (v: T) => SettingsFood | undefined,
  refName?: (v: T) => (id: string) => string,
): FieldSpec<T>[] {
  const detail = (v: T, ctx: ItemCtx, label: string): string | undefined => {
    const ref = refName?.(v)
    const name = (id: string) => (ref && id.startsWith('ref:') ? ref(id) : foodNameText(ctx, id))
    return foodCreateDetail(pick(v) ?? {}, name).find((l) => l.label === label)?.value
  }
  const spec = (key: string, label: string): FieldSpec<T> => ({
    key,
    label,
    text: (v, ctx) => detail(v, ctx, label) ?? DASH,
    show: (v, ctx) => detail(v, ctx, label) !== undefined,
  })
  return [
    {
      key: 'kind',
      label: '種類',
      text: (v) => FOOD_KIND_TEXT[pick(v)?.kind ?? ''] ?? FOOD_KIND_TEXT.food,
      // 一般食品不列種類，自訂組合才列
      show: (v) => pick(v)?.kind === 'recipe',
    },
    spec('brand', '品牌'),
    spec('base', '基準量'),
    ...NUTRIENTS.map((n) => spec(n.key, n.label)),
    spec('units', '換算單位'),
    spec('ingredients', '食材'),
    spec('source', '來源'),
  ]
}

// 食品名稱欄位（新食品、食品表單共用）
export const foodNameField = <T>(pick: (v: T) => { name?: string } | undefined): FieldSpec<T> =>
  field<T>('name', '名稱', (v) => pick(v)?.name || DASH)

// 食品的標題文字：名稱 · 品牌
export const foodTitle = (f: { name?: string; brand?: string } | undefined, fallback = ''): string =>
  [f?.name || fallback, f?.brand].filter(Boolean).join(' · ')

export const newFoodDef: ItemDef<DietNewFood> = {
  kind: 'new_food',
  label: '新食品',
  row(nf) {
    const f = nf.food
    const base = [f.base_amount, f.base_unit].filter((x) => !empty(x)).join(' ')
    return {
      label: '新食品',
      main: foodTitle(f),
      amount: f.nutrients?.energy != null ? { text: kcal(f.nutrients.energy) } : undefined,
      meta: base ? [{ text: `每 ${base}` }] : [],
      diffs: [],
      checked: nf.save,
      checkLabel: '加入食品資料庫',
    }
  },
  fields: [
    foodNameField<DietNewFood>((nf) => nf.food),
    // 列上已有勾選，展開時不列
    field<DietNewFood>('save', '加入食品資料庫', (nf) => (nf.save ? '加入' : '不加入'), () => false),
    ...foodDetailFields<DietNewFood>((nf) => nf.food as SettingsFood),
  ],
}

export const DIET_DEFS = {
  meal_entry: mealEntryDef,
  new_food: newFoodDef,
}

// 紀錄的時間文字：「日期 時間」（修改提案列首的粗體日期用）
export const mealWhen = (iso: string): string => `${dateTaipei(iso)} ${timeTaipei(iso)}`
