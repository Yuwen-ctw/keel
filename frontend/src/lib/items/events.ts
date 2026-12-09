import { AMEND_FIELDS, amendFormLine, changedFields, type Amendment, type AmendTarget } from '../amendmentEdit'
import { selectedTotals } from '../batchEdit'
import { categoryLabel, tagName } from '../catalog'
import { dateTaipei } from '../dates'
import { draftEntryInput, formatNutrient, sumNutrients } from '../diet'
import { normalizeFoodInput } from '../foodForm'
import type { BatchChanges, BatchView, DietAmendment, DietEntry, DietNewFood, DietPayload, EventDoc } from '../events'
import { LINE_KINDS, type BalanceLine, type Finance, type LineKind } from '../financeLines'
import { buildMealSet, draftEntryFromForm, mealFormValue, zeroNutrients, type MealFormValue } from '../mealForm'
import { formatMoney, group, isZeroMoney, negateMoney, sumMoney, type Currency } from '../money'
import { canEditSettings, foodErrorField, settingsOpResult } from '../settingsEdit'
import type { SettingsPayload } from '../settingsOps'
import { AMEND_TARGET_KIND, amendAfter, amendRow, financeAmendView, mealAmendView, type AmendView } from './amend'
import { baseDef, FINANCE_KIND_OF } from './defs'
import { budgetCurrency } from './finance'
import { nameText } from './format'
import type { AccountDiff, BatchItem } from './misc'
import { settingsItem, settingsKind, type SettingsItem } from './settings'
import type { FinanceKind, ItemCtx, ItemDef, ItemKind, RowView } from './types'

// 事件與項目之間的轉接：事件 → 卡片項目、事件 → 彈窗項目、彈窗項目 → payload、後端錯誤路徑 → 彈窗項目。
// 只用不含元件的定義（defs），lib 測試不載入 Vue 欄位元件

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type AnyEvent = EventDoc<any>

interface Payload {
  finance?: Omit<Finance, 'amendments'> & Partial<BatchView> & { amendments?: Amendment[] }
  diet?: DietPayload
  settings?: SettingsPayload
  analytics?: { diff?: AccountDiff[] }
  [k: string]: unknown
}
const payloadOf = (ev: AnyEvent): Payload => (ev.payload ?? {}) as Payload

// 讀取的資料可能是響應式物件，以 JSON 複製（不用 structuredClone）
const copy = <T>(v: T): T => (v === undefined ? v : JSON.parse(JSON.stringify(v)))
const same = (a: unknown, b: unknown): boolean => JSON.stringify(a) === JSON.stringify(b)

// ---- 卡片 ----

export interface CardItem {
  key: string
  kind: ItemKind
  row: RowView
  fields: { label: string; text: string }[]
  editable: boolean // 草稿時展開後有「修改這一項」
  sheetIndex?: number // 在彈窗項目中的位置；不在彈窗的項目（新食品、批次列、帳戶差異）沒有
}

// 展開內容：定義的欄位中要顯示者
function fieldTexts<T>(def: ItemDef<T>, v: T, ctx: ItemCtx): CardItem['fields'] {
  return def.fields.filter((f) => !f.show || f.show(v, ctx)).map((f) => ({ label: f.label, text: f.text(v, ctx) }))
}

// 記帳明細依 LINE_KINDS 排序的位置；卡片與彈窗項目順序一致
interface LineRef {
  group: LineKind
  index: number
  kind: FinanceKind
  line: unknown
}
function lineRefs(f: Finance): LineRef[] {
  const out: LineRef[] = []
  for (const group of LINE_KINDS) {
    ;((f[group] as unknown[] | undefined) ?? []).forEach((line, index) => out.push({ group, index, kind: FINANCE_KIND_OF[group], line }))
  }
  return out
}

// 修改項目：以目標種類呈現；作廢時展開為目前內容；找不到原紀錄時不能展開與修改（仍在彈窗中，可移除）
function amendItem(v: AmendView, i: number, draft: boolean, ctx: ItemCtx): CardItem {
  const def = baseDef(v.target)
  const after = amendAfter(v.action === 'void' ? { ...v, set: {} } : v)
  return {
    key: `amendments:${i}`,
    kind: v.target,
    row: amendRow(v, ctx),
    fields: after ? fieldTexts(def, after, ctx) : [],
    editable: draft && !!v.prior,
    sheetIndex: i,
  }
}

export function cardItems(ev: AnyEvent, ctx: ItemCtx): CardItem[] {
  const p = payloadOf(ev)
  const draft = ev.status === 'draft'
  switch (ev.kind) {
    case 'general':
    case 'salary':
      return lineRefs(p.finance ?? {}).map((r, i) => {
        const def = baseDef(r.kind)
        return {
          key: `${r.group}:${r.index}`,
          kind: r.kind,
          row: def.row(r.line, ctx),
          fields: fieldTexts(def, r.line, ctx),
          editable: draft,
          sheetIndex: i,
        }
      })
    case 'amendment':
      return (p.finance?.amendments ?? []).map((a, i) => amendItem(financeAmendView(a), i, draft, ctx))
    case 'meal_amendment':
      return (p.diet?.amendments ?? []).map((a, i) => amendItem(mealAmendView(a), i, draft, ctx))
    case 'meal': {
      const entryDef = baseDef('meal_entry')
      const foodDef = baseDef('new_food')
      const entries = (p.diet?.entries ?? []).map((e, i) => ({
        key: `entries:${i}`,
        kind: 'meal_entry' as const,
        row: entryDef.row(e, ctx),
        fields: fieldTexts(entryDef, e, ctx),
        editable: draft,
        sheetIndex: i,
      }))
      // 新食品接在紀錄之後，與彈窗項目順序一致
      const foods = (p.diet?.new_foods ?? []).map((nf, i) => ({
        key: `new_foods:${i}`,
        kind: 'new_food' as const,
        row: foodDef.row(nf, ctx),
        fields: fieldTexts(foodDef, nf, ctx),
        editable: draft,
        sheetIndex: entries.length + i,
      }))
      return [...entries, ...foods]
    }
    case 'settings_change': {
      const s = p.settings ?? { ops: [] }
      const editable = draft && canEditSettings(s)
      return s.ops.map((op, i) => {
        const kind = settingsKind(op)
        const def = baseDef(kind) as ItemDef<SettingsItem>
        const item = settingsItem(s, i)
        return { key: `ops:${i}`, kind, row: def.row(item, ctx), fields: fieldTexts(def, item, ctx), editable, sheetIndex: i }
      })
    }
    case 'batch_edit': {
      const def = baseDef('batch_row') as ItemDef<BatchItem>
      const changes = p.finance?.changes ?? {}
      return (p.finance?.rows ?? []).map((row) => ({
        key: `rows:${row.line_id}`,
        kind: 'batch_row' as const,
        row: def.row({ row, changes }, ctx),
        fields: [],
        editable: false,
      }))
    }
    case 'snapshot_revision': {
      const def = baseDef('account_diff') as ItemDef<AccountDiff>
      return (p.analytics?.diff ?? []).map((d, i) => ({
        key: `diff:${i}`,
        kind: 'account_diff' as const,
        row: def.row(d, ctx),
        fields: [],
        editable: false,
      }))
    }
    default:
      return []
  }
}

// 批次修改的變更內容：「分類 → 生活／吃・加上標籤 #外食」；目錄載入中「…」、失敗「（無法讀取）」
function batchChangeText(c: BatchChanges, ctx: ItemCtx): string {
  const tags = (ids: string[]) =>
    Array.isArray(ctx.tagCats) ? ids.map((id) => `#${tagName(ctx.tagCats, id)}`).join('、') : nameText(ctx.tagCats, () => '')
  const parts: string[] = []
  if (c.category_id) parts.push(`分類 → ${nameText(ctx.expenseCats, () => categoryLabel(ctx.expenseCats, c.category_id!))}`)
  if (c.add_tag_ids?.length) parts.push(`加上標籤 ${tags(c.add_tag_ids)}`)
  if (c.remove_tag_ids?.length) parts.push(`移除標籤 ${tags(c.remove_tag_ids)}`)
  return parts.join('・')
}

// 組成行：依項目標籤計數（「支出 2・收入 1」）；修改提案依動作（「修改 2・作廢 1」）；批次修改為變更內容
export function composition(items: CardItem[], ev: AnyEvent, ctx: ItemCtx): string {
  const p = payloadOf(ev)
  if (ev.kind === 'batch_edit') return batchChangeText(p.finance?.changes ?? {}, ctx)
  const counts = new Map<string, number>()
  const add = (label: string, n = 1) => counts.set(label, (counts.get(label) ?? 0) + n)
  if (ev.kind === 'amendment' || ev.kind === 'meal_amendment') {
    const voids =
      ev.kind === 'amendment'
        ? (p.finance?.amendments ?? []).map((a) => a.action === 'void')
        : (p.diet?.amendments ?? []).map((a) => !!a.void)
    add('修改', voids.filter((v) => !v).length)
    add('作廢', voids.filter((v) => v).length)
  } else {
    for (const item of items) add(item.row.label)
  }
  return [...counts]
    .filter(([, n]) => n > 0)
    .map(([label, n]) => `${label} ${n}`)
    .join('・')
}

// 卡片要讀的食品（lib/foodCache）：列與展開欄位會以 ctx.food 查名稱或目前內容的 id。
// 設定變更草稿的修改食品（比對目前內容）、食品 op 的食材（同草稿新增的 ref: 不讀）；
// 飲食紀錄與修改提案中引用食品但沒有附名稱者，以及修改提案換成的食品
export function cardFoodIds(ev: AnyEvent): string[] {
  const p = payloadOf(ev)
  const ids = new Set<string>()
  const add = (id: unknown) => {
    if (typeof id === 'string' && id !== '' && !id.startsWith('ref:')) ids.add(id)
  }
  const unnamed = (e: { food_id?: unknown; food_name?: unknown } | undefined) => {
    if (e && !e.food_name) add(e.food_id)
  }
  if (ev.kind === 'settings_change') {
    for (const op of p.settings?.ops ?? []) {
      if (op.op === 'food_update' && ev.status === 'draft') add(op.id)
      if (op.op === 'food_create' || op.op === 'food_update') for (const g of op.food?.ingredients ?? []) add(g.food_id)
    }
  } else if (ev.kind === 'meal') {
    for (const e of p.diet?.entries ?? []) unnamed(e)
  } else if (ev.kind === 'meal_amendment') {
    for (const a of p.diet?.amendments ?? []) {
      const prior = (a.current ?? a.before) as { food_id?: unknown; food_name?: unknown } | undefined
      unnamed(prior)
      const next = a.preview as { food_id?: unknown } | undefined
      if (next && next.food_id !== prior?.food_id) add(next.food_id)
    }
  }
  return [...ids]
}

// ---- 頁尾彙總 ----

export interface Footer {
  lines: { text: string; ok?: boolean; bad?: boolean }[]
}

const currencyOf = (c: unknown): Currency => (c === 'USD' ? 'USD' : 'TWD')
const CURRENCY_ORDER: Currency[] = ['TWD', 'USD']

// 薪資：每個幣別一行「預算分配合計 ／ 收入」，相符 ok、不相符 bad
function salaryFooter(f: Finance, ctx: ItemCtx): Footer | null {
  const alloc = new Map<Currency, string[]>()
  const income = new Map<Currency, string[]>()
  const push = (m: Map<Currency, string[]>, c: Currency, v: string) => m.set(c, [...(m.get(c) ?? []), v])
  for (const x of f.incomes ?? []) push(income, currencyOf(x.currency), x.amount)
  for (const x of f.budget_entries ?? []) {
    if (x.kind === 'allocation') push(alloc, budgetCurrency(ctx, x.budget_id, x.currency), x.amount)
  }
  const lines = CURRENCY_ORDER.filter((c) => alloc.has(c) || income.has(c)).map((currency) => {
    const a = sumMoney(alloc.get(currency) ?? [])
    const i = sumMoney(income.get(currency) ?? [])
    const ok = isZeroMoney(sumMoney([a, negateMoney(i)]))
    const text = `預算分配合計 ${formatMoney(a, { currency })} ／ 收入 ${formatMoney(i, { currency })}`
    return ok ? { text, ok: true } : { text: `${text} 不相符`, bad: true }
  })
  return lines.length ? { lines } : null
}

// 飲食：合計熱量與蛋白質（引用食品的紀錄讀回時營養已依份量換算）
function mealFooter(entries: DietEntry[]): Footer | null {
  if (entries.length === 0) return null
  const sum = sumNutrients(entries.map((e) => e.nutrients))
  return { lines: [{ text: `合計 ${formatNutrient(sum.energy)} kcal ・ 蛋白質 ${formatNutrient(sum.protein)} g` }] }
}

// 批次修改：「已選 n ／ m 筆」與每個幣別的已選合計
function batchFooter(v: Partial<BatchView>): Footer {
  const rows = v.rows ?? []
  const n = rows.filter((r) => r.selected).length
  return {
    lines: [
      { text: `已選 ${group(String(n))} ／ ${group(String(rows.length))} 筆` },
      ...selectedTotals(rows).map((t) => ({ text: `已選合計 ${formatMoney(t.amount, { currency: currencyOf(t.currency) })}` })),
    ],
  }
}

export function cardFooter(ev: AnyEvent, ctx: ItemCtx): Footer | null {
  const p = payloadOf(ev)
  if (ev.kind === 'salary') return salaryFooter(p.finance ?? {}, ctx)
  if (ev.kind === 'meal') return mealFooter(p.diet?.entries ?? [])
  if (ev.kind === 'batch_edit') return batchFooter(p.finance ?? {})
  return null
}

// ---- 彈窗 ----

export interface SheetEntry {
  id: number
  kind: ItemKind
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  value: any // 表單值（記帳明細行、MealFormValue、SettingsItem…）
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  initial: any | null // 開啟時的值；新增項目與沒有表單的變更項目（作廢、找不到目標）為 null。是否新增以 source 判斷
  removed: boolean
  target?: Record<string, unknown> // 變更類：目標目前的值（比對、原紀錄列）
  void?: boolean
  source: { group: string; index: number } | null // 在原 payload 的位置（新增為 null）
  editable?: string[] // 可修改的欄位（記帳修改提案的白名單）；有時只驗證這些欄位，唯讀欄位不驗證
  deduct?: boolean // 週期性範本的扣款餘額（開啟時記下，或由扣款帳戶欄位新增）；其他餘額不會成為扣款
}

export interface EventAdapter {
  sheetKinds: ItemKind[] | null // 「+」可新增的種類；null = 沒有「+」
  entries(ev: AnyEvent): SheetEntry[]
  payload(ev: AnyEvent, entries: SheetEntry[], occurredOn: string | null): { payload: Record<string, unknown>; occurred_on: string }
  locate(field: string, entries: SheetEntry[]): { id: number; field: string } | null
  hasDate: boolean
  // 修改提案：這一項相對開啟時有修改，但相對原紀錄沒有任何欄位要改（送出的 set 會是空的）
  emptyChange?(ev: AnyEvent, e: SheetEntry): boolean
}

const live = (entries: SheetEntry[]) => entries.filter((e) => !e.removed)
// 子路徑的第一層鍵：tag_ids[1] → tag_ids、components[0].quantity → components
const topKey = (path: string) => path.split(/[.[]/)[0]
// 飲食的營養素錯誤顯示在該營養素欄位（nutrients.energy → energy）；引用食品（food_id、food_ref）的錯誤顯示在品名欄（引用欄位）
const MEAL_REF_KEYS = ['food_id', 'food_ref']
function mealKey(path: string): string {
  if (path.startsWith('nutrients.')) return path.slice('nutrients.'.length)
  const k = topKey(path)
  return MEAL_REF_KEYS.includes(k) ? 'name' : k
}

// 以「送出陣列的索引」找回彈窗項目：送出時的陣列由 live entries 依序組成，索引直接對到項目
function locateIn(list: SheetEntry[], index: string, field: string): { id: number; field: string } | null {
  const e = list[Number(index)]
  return e ? { id: e.id, field } : null
}

// ---- 記帳、薪資 ----

const FINANCE_KINDS: FinanceKind[] = LINE_KINDS.map((k) => FINANCE_KIND_OF[k])
const FINANCE_PATH = /(?:^|\.)(expenses|incomes|budget_entries|transfers|balances|trades)\[(\d+)\](?:\.(.+))?$/

// 送出時的分組：依 LINE_KINDS 分陣列，同種類內依彈窗項目順序（新增項接在同種類末端），移除項略過
function financeGroups(entries: SheetEntry[]): Record<LineKind, SheetEntry[]> {
  return Object.fromEntries(
    LINE_KINDS.map((g) => [g, live(entries).filter((e) => e.kind === FINANCE_KIND_OF[g])]),
  ) as Record<LineKind, SheetEntry[]>
}

const financeAdapter: EventAdapter = {
  sheetKinds: FINANCE_KINDS,
  hasDate: true,
  entries: (ev) =>
    lineRefs(payloadOf(ev).finance ?? {}).map((r, id) => ({
      id,
      kind: r.kind,
      value: copy(r.line),
      initial: copy(r.line),
      removed: false,
      source: { group: r.group, index: r.index },
    })),
  payload(ev, entries, occurredOn) {
    const groups = financeGroups(entries)
    const finance: Record<string, unknown[]> = {}
    for (const g of LINE_KINDS) if (groups[g].length) finance[g] = groups[g].map((e) => e.value)
    return { payload: { ...payloadOf(ev), finance }, occurred_on: occurredOn ?? ev.occurred_on }
  },
  locate(field, entries) {
    if (field === 'occurred_on') return { id: -1, field: 'occurred_on' }
    const m = FINANCE_PATH.exec(field)
    // 只有索引的路徑（finance.expenses[2]）歸到項目，欄位為 ''
    return m ? locateIn(financeGroups(entries)[m[1] as LineKind], m[2], m[3] ? topKey(m[3]) : '') : null
  },
}

// ---- 週期性範本 ----

// 範本的扣款：項目只有一筆支出、餘額只有記下的扣款餘額（或沒有餘額）時成立。
// 扣款餘額（沒有時為 null）不列為項目，由支出表單下方的扣款帳戶欄位編輯，送出時依支出金額產生 delta。
// 其他餘額（開啟時沒記下、新增的）一律是一般項目，即使形狀相同也不當成扣款
export interface Deduction {
  expense: SheetEntry
  balance: SheetEntry | null
}
function deductionShape(list: SheetEntry[]): { expense: SheetEntry; balances: SheetEntry[] } | null {
  const others = list.filter((e) => e.kind !== 'balance')
  const balances = list.filter((e) => e.kind === 'balance')
  if (others.length !== 1 || others[0].kind !== 'expense' || balances.length > 1) return null
  return { expense: others[0], balances }
}
export function templateDeduction(entries: SheetEntry[]): Deduction | null {
  const shape = deductionShape(live(entries))
  if (!shape) return null
  const balance = shape.balances[0] ?? null
  if (balance && (!balance.deduct || (balance.value as BalanceLine).delta == null)) return null
  return { expense: shape.expense, balance }
}

// 開啟時條件成立（一筆支出、至多一筆增減餘額）：記下那筆餘額是扣款
function markDeduction(entries: SheetEntry[]): SheetEntry[] {
  const b = deductionShape(entries)?.balances[0]
  if (!b || (b.value as BalanceLine).delta == null) return entries
  return entries.map((e) => (e.id === b.id ? { ...e, deduct: true } : e))
}

const FIRST_BALANCE = /(?:^|\.)balances\[0\]/

// 範本模式：沒有事件日期。deduction 時扣款餘額送出 { account_id, delta: -支出金額 }，
// 後端的 balances[0] 錯誤歸到支出的扣款帳戶欄位
export function templateAdapter(deduction: boolean): EventAdapter {
  const deductionOf = (entries: SheetEntry[]) => (deduction ? templateDeduction(entries) : null)
  return {
    sheetKinds: FINANCE_KINDS,
    hasDate: false,
    entries: (ev) => (deduction ? markDeduction(financeAdapter.entries(ev)) : financeAdapter.entries(ev)),
    payload(ev, entries) {
      const d = deductionOf(entries)
      const b = d?.balance
      const list = b
        ? entries.map((e) =>
            e.id === b.id
              ? { ...e, value: { account_id: (b.value as BalanceLine).account_id, delta: negateMoney(d.expense.value.amount) } }
              : e,
          )
        : entries
      return financeAdapter.payload(ev, list, null)
    },
    locate(field, entries) {
      const d = deductionOf(entries)
      if (d && FIRST_BALANCE.test(field)) return { id: d.expense.id, field: 'deduct_account' }
      return financeAdapter.locate(field, entries)
    },
  }
}

// ---- 飲食 ----

const ENTRY_PATH = /(?:^|\.)entries\[(\d+)\](?:\.(.+))?$/
const NEW_FOOD_PATH = /(?:^|\.)new_foods\[(\d+)\](?:\.(.+))?$/

// 送出時的陣列：紀錄與新食品各自依彈窗項目順序，移除項略過
const mealEntries = (entries: SheetEntry[]) => live(entries).filter((e) => e.kind === 'meal_entry')
const newFoodEntries = (entries: SheetEntry[]) => live(entries).filter((e) => e.kind === 'new_food')

// 新食品的錯誤欄位：food.<欄位> 歸到欄位區的欄位，營養素為營養素鍵（food.nutrients.energy → energy）
const newFoodKey = (path: string) => mealKey(path.startsWith('food.') ? path.slice('food.'.length) : path)

// 新增紀錄的比較基準：沒有營養與引用，來源自訂
const blankEntry = (): DietEntry => ({
  eaten_at: '',
  meal_tag: null,
  name: '',
  food_id: null,
  quantity: null,
  unit: null,
  nutrients: zeroNutrients(),
  source: 'user',
  note: '',
})

const mealAdapter: EventAdapter = {
  // 「+」只新增飲食紀錄
  sheetKinds: ['meal_entry'],
  hasDate: false,
  entries(ev) {
    const diet = payloadOf(ev).diet ?? {}
    const entries: SheetEntry[] = (diet.entries ?? []).map((e, index) => ({
      id: index,
      kind: 'meal_entry',
      value: mealFormValue(copy(e)),
      initial: mealFormValue(copy(e)),
      removed: false,
      source: { group: 'entries', index },
    }))
    // 新食品接在紀錄之後，值為 NewFoodFields 的 DietNewFood
    const foods: SheetEntry[] = (diet.new_foods ?? []).map((nf, index) => ({
      id: entries.length + index,
      kind: 'new_food',
      value: copy(nf),
      initial: copy(nf),
      removed: false,
      source: { group: 'new_foods', index },
    }))
    return [...entries, ...foods]
  },
  payload(ev, entries) {
    const p = payloadOf(ev)
    const diet = p.diet ?? {}
    const list = mealEntries(entries).map((e) => {
      const base = e.source ? (diet.entries ?? [])[e.source.index] : blankEntry()
      // 沒改的紀錄照原樣送回；有改的由表單值換回草稿紀錄（引用、營養與份量換算的規則在 mealForm）
      const entry = e.initial && same(e.value, e.initial) ? base : draftEntryFromForm(e.value as MealFormValue, base)
      return draftEntryInput(entry) as DietEntry
    })
    // 新食品：沒改送原內容，有改送整理後的表單值（與設定變更的食品 op 相同的整理）
    const foods = newFoodEntries(entries).map((e) => {
      if (e.source && same(e.value, e.initial)) return (diet.new_foods ?? [])[e.source.index]
      const nf = e.value as DietNewFood
      return { ...nf, food: normalizeFoodInput(nf.food) }
    })
    // 事件日期由送出後第一筆的用餐時間（台北日期）決定
    return {
      payload: { ...p, diet: { ...diet, entries: list, new_foods: diet.new_foods === undefined && foods.length === 0 ? undefined : foods } },
      occurred_on: list[0]?.eaten_at ? dateTaipei(list[0].eaten_at) : ev.occurred_on,
    }
  },
  locate(field, entries) {
    const m = ENTRY_PATH.exec(field)
    if (m) return locateIn(mealEntries(entries), m[1], m[2] ? mealKey(m[2]) : '')
    const f = NEW_FOOD_PATH.exec(field)
    return f ? locateIn(newFoodEntries(entries), f[1], f[2] ? newFoodKey(f[2]) : '') : null
  },
}

// ---- 修改提案（記帳、飲食）----

const AMEND_PATH = /(?:^|\.)amendments\[(\d+)\](?:\.(.+))?$/

// set 底下的欄位歸到表單欄位；其他（target_id 等）只歸到項目
function amendLocate(key: (path: string) => string) {
  return (field: string, entries: SheetEntry[]) => {
    const m = AMEND_PATH.exec(field)
    if (!m) return null
    const rest = m[2] ?? ''
    return locateIn(live(entries), m[1], rest.startsWith('set.') ? key(rest.slice(4)) : '')
  }
}

// 修改提案一項要送出的 set：沒有修改（作廢、找不到目標、與開啟時相同）時沿用草稿的 set（kept），
// 否則依表單值重新產生
interface AmendSet {
  set: Record<string, unknown> | undefined
  kept: boolean
}
const isEmptyChange = (r: AmendSet): boolean => !r.kept && Object.keys(r.set ?? {}).length === 0

// 記帳：set 為表單值與目標目前值的差異
function financeAmendSet(a: Amendment, e: SheetEntry): AmendSet {
  if (a.action === 'void' || !a.current || !e.value || same(e.value, e.initial)) return { set: a.set, kept: true }
  return { set: changedFields(e.value, a.current, AMEND_FIELDS[a.target as AmendTarget]), kept: false }
}

// 飲食：set 的產生規則與已確認紀錄的修改相同（buildMealSet）
function mealAmendSet(a: DietAmendment, e: SheetEntry): AmendSet {
  if (a.void || !a.current || !a.preview || !e.value || same(e.value, e.initial)) return { set: a.set, kept: true }
  const set = buildMealSet(e.value as MealFormValue, a.current as unknown as DietEntry, a.preview as unknown as DietEntry, a.set)
  return { set, kept: false }
}

const amendmentAdapter: EventAdapter = {
  sheetKinds: null,
  hasDate: false,
  entries: (ev) =>
    (payloadOf(ev).finance?.amendments ?? []).map((a, id) => {
      const target = copy(a.current)
      // 表單初始值為目前內容套上提案的修改
      const line = target ? amendFormLine(a.target as AmendTarget, target, copy(a.set ?? {})) : null
      return {
        id,
        kind: AMEND_TARGET_KIND[a.target as AmendTarget],
        value: copy(line),
        initial: copy(line),
        removed: false,
        target,
        void: a.action === 'void',
        editable: AMEND_FIELDS[a.target as AmendTarget],
        source: { group: 'amendments', index: id },
      }
    }),
  payload(ev, entries) {
    const p = payloadOf(ev)
    const list = p.finance?.amendments ?? []
    // 只送輸入欄位（current、before 是讀取時附上的顯示資料）
    const amendments = live(entries).map((e) => {
      const a = list[e.source!.index]
      return { target: a.target, target_id: a.target_id, action: a.action, set: financeAmendSet(a, e).set }
    })
    return { payload: { ...p, finance: { amendments } }, occurred_on: ev.occurred_on }
  },
  locate: amendLocate(topKey),
  emptyChange: (ev, e) => isEmptyChange(financeAmendSet(payloadOf(ev).finance!.amendments![e.source!.index], e)),
}

const mealAmendmentAdapter: EventAdapter = {
  sheetKinds: null,
  hasDate: false,
  entries: (ev) =>
    (payloadOf(ev).diet?.amendments ?? []).map((a: DietAmendment, id) => {
      // 表單初始值為套用提案後的預覽；沒有預覽（作廢、目標不可見）時沒有表單
      const value = a.preview ? mealFormValue(copy(a.preview) as unknown as DietEntry) : null
      return {
        id,
        kind: 'meal_entry' as const,
        value,
        initial: copy(value),
        removed: false,
        target: copy(a.current),
        void: !!a.void,
        source: { group: 'amendments', index: id },
      }
    }),
  payload(ev, entries) {
    const p = payloadOf(ev)
    const diet = p.diet ?? {}
    const list = diet.amendments ?? []
    // 只送 target_id、set、void
    const amendments = live(entries).map((e) => {
      const a = list[e.source!.index]
      return { target_id: a.target_id, set: mealAmendSet(a, e).set, void: a.void }
    })
    return { payload: { ...p, diet: { ...diet, amendments } }, occurred_on: ev.occurred_on }
  },
  locate: amendLocate(mealKey),
  emptyChange: (ev, e) => isEmptyChange(mealAmendSet(payloadOf(ev).diet!.amendments![e.source!.index], e)),
}

// ---- 設定變更 ----

const OPS_PATH = /(?:^|\.)ops\[(\d+)\](?:\.(.+))?$/

// 食品 op 的錯誤（food.<欄位>）歸到食品欄位區的欄位
function opKey(path: string): string {
  if (!path.startsWith('food.')) return topKey(path)
  const sub = path.slice('food.'.length)
  return foodErrorField(sub) || topKey(sub)
}

const settingsAdapter: EventAdapter = {
  sheetKinds: null,
  hasDate: false,
  entries: (ev) => {
    const s = payloadOf(ev).settings ?? { ops: [] }
    return s.ops.map((op, id) => ({
      id,
      kind: settingsKind(op),
      value: settingsItem(copy(s), id),
      initial: settingsItem(copy(s), id),
      removed: false,
      source: { group: 'ops', index: id },
    }))
  },
  payload(ev, entries) {
    const p = payloadOf(ev)
    const ops = p.settings?.ops ?? []
    // 只送 ops（names、refs、before 是讀取時附上的顯示資料）；表單值經 settingsOpResult 整理（食品 op 的 food 是表單值）
    const next = live(entries).map((e) => {
      const orig = e.source ? ops[e.source.index] : (e.value as SettingsItem).op
      return settingsOpResult((e.value as SettingsItem).op, orig) ?? orig
    })
    return { payload: { ...p, settings: { ops: next } }, occurred_on: ev.occurred_on }
  },
  locate(field, entries) {
    const m = OPS_PATH.exec(field)
    return m ? locateIn(live(entries), m[1], m[2] ? opKey(m[2]) : '') : null
  },
}

// 依事件種類的轉接器；批次修改（列上勾選）、快照修正（不能修改）與含無法修改 op 的設定變更沒有
// 事件種類的名稱：卡片標題與修改彈窗標題共用
export const EVENT_KIND_NAME: Record<string, string> = {
  general: '記帳',
  salary: '薪資',
  meal: '飲食',
  amendment: '修改提案',
  meal_amendment: '飲食修改提案',
  settings_change: '設定變更',
}

// 草稿含投資交易（或修改投資交易的提案）：需要標的清單判斷新標的，確認後標的清單可能改變
export function hasTrades(ev: AnyEvent): boolean {
  const f = payloadOf(ev).finance
  return (f?.trades?.length ?? 0) > 0 || ((f?.amendments ?? []) as Amendment[]).some((a) => a.target === 'investment_trade')
}

export function adapterFor(ev: AnyEvent): EventAdapter | null {
  switch (ev.kind) {
    case 'general':
    case 'salary':
      return financeAdapter
    case 'meal':
      return mealAdapter
    case 'amendment':
      return amendmentAdapter
    case 'meal_amendment':
      return mealAmendmentAdapter
    case 'settings_change':
      return canEditSettings(payloadOf(ev).settings ?? { ops: [] }) ? settingsAdapter : null
    default:
      return null
  }
}
