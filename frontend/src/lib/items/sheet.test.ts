import { describe, expect, it } from 'vitest'
import type { Nutrients } from '../diet'
import type { DietEntry, EventDoc } from '../events'
import { baseDef } from './defs'
import { adapterFor } from './events'
import {
  addEntry,
  applyServerError,
  DATE_ID,
  dirtyCount,
  initSheet,
  isDirty,
  normalizeUntouched,
  removeCurrent,
  selectEntry,
  updateEntry,
  validateAll,
  visibleEntries,
  type SheetState,
} from './sheet'
import { makeTestCtx } from './testCtx'

const ctx = makeTestCtx()
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const event = (kind: string, payload: Record<string, unknown>, over: Partial<EventDoc<any>> = {}): EventDoc<any> => ({
  id: 'e1',
  kind,
  status: 'draft',
  occurred_on: '2026-12-08',
  note: '',
  payload,
  ...over,
})
const expense = (amount: string, merchant = '') => ({
  amount, currency: 'TWD', merchant, item: '', note: '', category_id: 'c1', tag_ids: [], budget_override_id: null,
})
const income = (amount: string, account = 'a1', currency = 'TWD') => ({ amount, currency, category_id: 'i1', account_id: account, note: '' })
const nutrients = (energy: string): Nutrients => ({
  energy, protein: '10', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
})
const meal = (name: string, eatenAt: string, over: Partial<DietEntry> = {}): DietEntry => ({
  eaten_at: eatenAt, meal_tag: 'lunch', name, food_id: null, quantity: '1', unit: '份', nutrients: nutrients('300'),
  source: 'label', note: '', ...over,
})
const currentExpense = {
  amount: '120', currency: 'TWD', merchant: '八方雲集', item: '鍋貼', note: '', category_id: 'c1', tag_ids: [],
  budget_override_id: null, occurred_on: '2026-12-02',
}

const open = (ev: EventDoc<unknown>, start = 0): SheetState => initSheet(adapterFor(ev)!, ev, start, ctx)
const entry = (s: SheetState, id: number) => s.entries.find((e) => e.id === id)!
const edit = (s: SheetState, id: number, patch: Record<string, unknown>) => updateEntry(s, id, { ...entry(s, id).value, ...patch })
const dirty = (s: SheetState, id: number) => isDirty(entry(s, id), baseDef(entry(s, id).kind), ctx)

const threeExpenses = () => event('general', { finance: { expenses: [expense('100'), expense('200'), expense('300')] } })

describe('initSheet', () => {
  it('opens at the given item; finance has the event date, meal has none', () => {
    const s = open(threeExpenses(), 1)
    expect(s.current).toBe(1)
    expect(s.date).toBe('2026-12-08')
    expect(s.errors.size).toBe(0)
    expect(s.general).toBe('')
    expect(open(event('meal', { diet: { entries: [meal('蛋餅', '2026-12-08T00:00:00Z')] } })).date).toBeNull()
  })
})

describe('isDirty', () => {
  it('edit then switch keeps value and dirty dot', () => {
    let s = open(threeExpenses())
    s = edit(s, 0, { amount: '999' })
    s = selectEntry(s, 1)
    expect(s.current).toBe(1)
    s = selectEntry(s, 0)
    expect(entry(s, 0).value.amount).toBe('999')
    expect(dirty(s, 0)).toBe(true)
    expect(dirty(s, 1)).toBe(false)
  })

  it('dirtyCount counts edits, additions and removals', () => {
    let s = open(threeExpenses())
    expect(dirtyCount(s, ctx)).toBe(0)
    s = edit(s, 0, { note: '早餐' })
    s = removeCurrent(selectEntry(s, 1))
    s = addEntry(s, 'income', ctx)
    expect(dirtyCount(s, ctx)).toBe(3)
    // 移除未儲存的新項目後不再計入
    s = removeCurrent(s)
    expect(dirtyCount(s, ctx)).toBe(2)
  })

  it('reverting a field removes it from set and from dirty count', () => {
    const ev = event('amendment', {
      finance: { amendments: [{ target: 'expense_line', target_id: 'x1', action: 'update', set: { amount: '65' }, current: currentExpense }] },
    })
    const a = adapterFor(ev)!
    const setOf = (s: SheetState) =>
      (a.payload(ev, s.entries, s.date).payload.finance as { amendments: { set: Record<string, unknown> }[] }).amendments[0].set
    let s = open(ev)
    s = edit(s, 0, { note: '折價券' })
    expect(dirtyCount(s, ctx)).toBe(1)
    expect(setOf(s)).toEqual({ amount: '65', note: '折價券' })
    // 備註改回開啟時的值：不再是未儲存的修改，set 也不含備註
    s = edit(s, 0, { note: '' })
    expect(dirtyCount(s, ctx)).toBe(0)
    expect(setOf(s)).toEqual({ amount: '65' })
    // 金額按「還原」回到原紀錄的值：set 不含金額（相對草稿是一項修改）
    s = edit(s, 0, { amount: '120' })
    expect(setOf(s)).toEqual({})
    expect(dirtyCount(s, ctx)).toBe(1)
  })

  it('values that differ only where no field text shows are not dirty', () => {
    let s = open(event('meal', { diet: { entries: [meal('蛋餅', '2026-12-08T00:00:00Z')] } }))
    // 數量前後空白、custom 旗標都不影響欄位文字
    s = edit(s, 0, { quantity: ' 1 ', custom: true })
    expect(dirty(s, 0)).toBe(false)
  })

  it('a draft income whose currency differs from its account is not dirty on open and saves the account currency', () => {
    // 富邦美元為 USD：開啟時 value 與 initial 一起正規化，沒動任何欄位不算未儲存
    const ev = event('general', { finance: { incomes: [income('500', 'a2', 'TWD')] } })
    const s = open(ev)
    expect(entry(s, 0).value.currency).toBe('USD')
    expect(dirtyCount(s, ctx)).toBe(0)
    // 記帳 payload 一律送表單值：送出的是正規化後的幣別
    const out = adapterFor(ev)!.payload(ev, s.entries, s.date).payload.finance as { incomes: { currency: string }[] }
    expect(out.incomes[0].currency).toBe('USD')
  })

  it('normalizeUntouched rebases initial when the field area already normalised the value', () => {
    // IncomeFields 先把幣別 emit 成帳戶幣別、initial 還沒正規化：兩邊正規化後相同，不算未儲存
    const ev = event('general', { finance: { incomes: [income('500', 'a2', 'TWD')] } })
    let s = initSheet(adapterFor(ev)!, ev, 0, makeTestCtx({ accounts: null }))
    s = edit(s, 0, { currency: 'USD' })
    s = normalizeUntouched(s, ctx)
    expect(entry(s, 0).initial.currency).toBe('USD')
    expect(dirtyCount(s, ctx)).toBe(0)
  })

  it('normalizeUntouched rebases untouched entries once accounts load; edited entries only normalise the value', () => {
    const ev = event('general', { finance: { incomes: [income('500', 'a2', 'TWD'), income('300', 'a2', 'TWD')] } })
    const loading = makeTestCtx({ accounts: null })
    let s = initSheet(adapterFor(ev)!, ev, 0, loading)
    // 帳戶清單未載入：不正規化
    expect(entry(s, 0).value.currency).toBe('TWD')
    s = edit(s, 1, { amount: '350' })
    s = normalizeUntouched(s, ctx)
    expect([entry(s, 0).value.currency, entry(s, 0).initial.currency]).toEqual(['USD', 'USD'])
    expect([entry(s, 1).value.currency, entry(s, 1).initial.currency]).toEqual(['USD', 'TWD'])
    expect(dirtyCount(s, ctx)).toBe(1)
  })

  it('name fields compare raw values while the catalog is loading', () => {
    const loading = makeTestCtx({ expenseCats: null })
    let s = open(threeExpenses())
    s = edit(s, 0, { category_id: 'c2' })
    expect(isDirty(entry(s, 0), baseDef('expense'), loading)).toBe(true)
    expect(isDirty(entry(s, 1), baseDef('expense'), loading)).toBe(false)
  })
})

describe('removeCurrent', () => {
  it('remove disabled with one visible entry', () => {
    const one = open(event('general', { finance: { expenses: [expense('100')] } }))
    expect(removeCurrent(one)).toBe(one)
    let s = open(event('general', { finance: { expenses: [expense('100'), expense('200')] } }))
    s = removeCurrent(s)
    expect(visibleEntries(s).map((e) => e.id)).toEqual([1])
    expect(s.current).toBe(1)
    expect(removeCurrent(s)).toBe(s)
  })

  it('skip 的項目不算一項，也不會切過去', () => {
    const two = open(event('general', { finance: { expenses: [expense('100'), expense('200')] } }))
    expect(removeCurrent(two, 1)).toBe(two)
    const three = open(threeExpenses())
    const s = removeCurrent(selectEntry(three, 1), 2)
    expect(s.current).toBe(0)
  })

  it('removing new entry deletes it; removing an existing one marks it and moves to a neighbour', () => {
    let s = open(threeExpenses(), 2)
    s = addEntry(s, 'expense', ctx)
    expect(s.current).toBe(3)
    s = removeCurrent(s)
    expect(s.entries.map((e) => e.id)).toEqual([0, 1, 2])
    // 移除最後一項時切到前一項
    expect(s.current).toBe(2)
    s = removeCurrent(selectEntry(s, 1))
    expect(entry(s, 1).removed).toBe(true)
    expect(s.current).toBe(2)
    expect(visibleEntries(s).map((e) => e.id)).toEqual([0, 2])
  })
})

describe('addEntry', () => {
  it('add finance entry goes after same kind', () => {
    let s = open(event('general', { finance: { expenses: [expense('1'), expense('2')], incomes: [income('3')] } }), 2)
    s = addEntry(s, 'expense', ctx)
    expect(s.entries.map((e) => [e.id, e.kind])).toEqual([[0, 'expense'], [1, 'expense'], [3, 'expense'], [2, 'income']])
    expect(s.current).toBe(3)
    expect(entry(s, 3)).toMatchObject({ initial: null, source: null, removed: false })
    expect(entry(s, 3).value).toEqual(baseDef('expense').blank!(ctx, []))
    // 沒有同種類時依「支出、收入、預算異動、轉移、餘額、投資交易」的位置插入
    s = addEntry(s, 'trade', ctx)
    s = addEntry(s, 'budget_entry', ctx)
    expect(s.entries.map((e) => e.kind)).toEqual(['expense', 'expense', 'expense', 'income', 'budget_entry', 'trade'])
    expect(s.current).toBe(5)
  })

  it('新增、移除後再新增：id 不重複使用', () => {
    let s = open(event('general', { finance: { expenses: [expense('1')] } }))
    s = addEntry(s, 'expense', ctx)
    const first = s.current
    s = removeCurrent(s)
    s = addEntry(s, 'income', ctx)
    expect(s.current).not.toBe(first)
    expect(new Set(s.entries.map((e) => e.id)).size).toBe(s.entries.length)
  })

  it('meal add copies last time and tag', () => {
    const ev = event('meal', {
      diet: {
        entries: [meal('蛋餅', '2026-12-08T00:00:00Z', { meal_tag: 'breakfast' }), meal('奶茶', '2026-12-08T00:30:00Z', { meal_tag: 'snack' })],
        new_foods: [{ ref: 'n1', save: true, food: { name: '燕麥', brand: '' } }],
      },
    })
    let s = open(ev)
    s = addEntry(s, 'meal_entry', ctx)
    // 新紀錄接在紀錄末端、新食品之前
    expect(s.entries.map((e) => [e.id, e.kind])).toEqual([[0, 'meal_entry'], [1, 'meal_entry'], [3, 'meal_entry'], [2, 'new_food']])
    expect(s.current).toBe(3)
    expect(entry(s, 3).value).toMatchObject({ eaten_at: '2026-12-08T08:30', meal_tag: 'snack', name: '' })
  })
})

describe('validateAll', () => {
  it('validateAll jumps to first error', () => {
    let s = open(threeExpenses())
    s = edit(s, 2, { amount: '' })
    s = validateAll(s, ctx)
    expect(s.current).toBe(2)
    expect([...s.errors]).toEqual([[2, { amount: '請輸入金額' }]])
    // 修正後重新驗證，錯誤清空
    s = validateAll(edit(s, 2, { amount: '50' }), ctx)
    expect(s.errors.size).toBe(0)
    expect(s.current).toBe(2)
  })

  it('removed entries are not validated; empty event date is an error', () => {
    let s = open(threeExpenses())
    s = edit(s, 1, { amount: '' })
    s = removeCurrent(selectEntry(s, 1))
    s = validateAll({ ...s, date: '' }, ctx)
    expect([...s.errors]).toEqual([[DATE_ID, { occurred_on: '請選擇日期' }]])
  })

  it('new meal entry without time and component-reported errors block saving', () => {
    let s = open(event('meal', { diet: { entries: [meal('蛋餅', '2026-12-08T00:00:00Z'), meal('奶茶', '2026-12-08T00:30:00Z')] } }))
    s = addEntry(s, 'meal_entry', ctx)
    s = edit(s, 2, { name: '茶葉蛋', eaten_at: '' })
    expect(validateAll(s, ctx).errors.get(2)).toEqual({ eaten_at: '請選擇時間' })
    expect(validateAll(s, ctx).current).toBe(2)
    // 欄位區回報的錯誤（例如品名欄的食品尚未選定）一併納入，切到第一個有錯的項目
    const out = validateAll(s, ctx, new Map([[1, { name: '請選擇食品' }]]))
    expect(out.current).toBe(1)
    expect(out.errors.get(1)).toEqual({ name: '請選擇食品' })
    expect(out.errors.get(2)).toEqual({ eaten_at: '請選擇時間' })
  })

  it('meal amendment uses change rules against the target', () => {
    const current = meal('蛋餅', '2026-12-08T00:00:00Z', { id: 'm1' })
    const ev = event('meal_amendment', {
      diet: { amendments: [{ target_id: 'm1', set: { note: 'a' }, current, preview: { ...current, note: 'a' } }, { target_id: 'm2', void: true, current }] },
    })
    let s = open(ev)
    s = edit(s, 0, { quantity: '' })
    // 已入帳紀錄的修改不能清空份量；作廢項目沒有表單、不驗證
    expect([...validateAll(s, ctx).errors]).toEqual([[0, { quantity: '請輸入數量' }]])
  })
})

describe('validateAll amendments', () => {
  it('void finance amendment is not validated', () => {
    // 作廢項目沒有可編輯欄位：即使目標內容不完整也不擋
    const ev = event('amendment', {
      finance: { amendments: [{ target: 'expense_line', target_id: 'x1', action: 'void', current: { ...currentExpense, amount: '' } }] },
    })
    const s = open(ev)
    expect(entry(s, 0).void).toBe(true)
    expect(validateAll(s, ctx).errors.size).toBe(0)
  })

  it('income amendment is not normalised, so set carries no currency', () => {
    // 修改提案的幣別不可修改：目標幣別與帳戶不同也不正規化
    const current = { ...income('500', 'a2', 'TWD'), occurred_on: '2026-12-02' }
    const ev = event('amendment', {
      finance: { amendments: [{ target: 'income_line', target_id: 'i1', action: 'update', set: { note: 'a' }, current }] },
    })
    const a = adapterFor(ev)!
    let s = open(ev)
    expect(entry(s, 0).value.currency).toBe('TWD')
    s = normalizeUntouched(edit(s, 0, { note: 'b' }), ctx)
    expect(entry(s, 0).value.currency).toBe('TWD')
    const set = (a.payload(ev, s.entries, s.date).payload.finance as { amendments: { set: Record<string, unknown> }[] }).amendments[0].set
    expect(set).toEqual({ note: 'b' })
  })

  // 相對草稿有修改、但相對原紀錄沒有任何欄位要改（set 為空）：項目層級錯誤，不送出
  const emptyOf = (ev: EventDoc<unknown>) => {
    const a = adapterFor(ev)!
    return (e: Parameters<NonNullable<typeof a.emptyChange>>[1]) => a.emptyChange!(ev, e)
  }
  const EMPTY_MSG = '這一項沒有要修改的欄位，請移除這一項'

  it('finance amendment reverted to the original record is an item error', () => {
    const ev = event('amendment', {
      finance: { amendments: [
        { target: 'expense_line', target_id: 'x1', action: 'update', set: { amount: '65' }, current: currentExpense },
        { target: 'expense_line', target_id: 'x2', action: 'void', current: currentExpense },
      ] },
    })
    let s = open(ev)
    // 沒有修改（與草稿相同）：照草稿送出，不算錯
    expect(validateAll(s, ctx, new Map(), null, emptyOf(ev)).errors.size).toBe(0)
    s = edit(s, 0, { amount: '120' })
    const out = validateAll(s, ctx, new Map(), null, emptyOf(ev))
    expect([...out.errors]).toEqual([[0, { '': EMPTY_MSG }]])
    // 改成其他值就沒有錯
    s = edit(s, 0, { amount: '130' })
    expect(validateAll(s, ctx, new Map(), null, emptyOf(ev)).errors.size).toBe(0)
  })

  it('meal amendment reverted to the original record is an item error', () => {
    const current = meal('蛋餅', '2026-12-08T00:00:00Z', { id: 'm1' })
    const ev = event('meal_amendment', {
      diet: { amendments: [
        { target_id: 'm1', set: { note: 'a' }, current, preview: { ...current, note: 'a' } },
        { target_id: 'm2', void: true, current },
      ] },
    })
    let s = open(ev)
    expect(validateAll(s, ctx, new Map(), null, emptyOf(ev)).errors.size).toBe(0)
    s = edit(s, 0, { note: '' })
    expect([...validateAll(s, ctx, new Map(), null, emptyOf(ev)).errors]).toEqual([[0, { '': EMPTY_MSG }]])
  })

  it('finance amendment validates only editable fields', () => {
    // 轉移的帳戶唯讀：即使目標的轉入帳戶是空的也不擋；可修改的金額空白仍要擋
    const current = { from_account_id: 'a1', to_account_id: '', amount_from: '100', amount_to: '100', fx_rate: null, note: '', occurred_on: '2026-12-02' }
    const ev = event('amendment', {
      finance: { amendments: [{ target: 'transfer', target_id: 't1', action: 'update', set: { note: 'a' }, current }] },
    })
    let s = open(ev)
    expect(validateAll(s, ctx).errors.size).toBe(0)
    s = edit(s, 0, { amount_from: '' })
    expect([...validateAll(s, ctx).errors]).toEqual([[0, { amount_from: '請輸入金額' }]])
  })
})

describe('applyServerError', () => {
  it('applyServerError routes to entry and field; unknown path goes to general; occurred_on goes to date', () => {
    const ev = threeExpenses()
    const a = adapterFor(ev)!
    let s = open(ev)
    s = applyServerError(s, a, 'finance.expenses[1].amount', '金額格式不符')
    expect(s.current).toBe(1)
    expect(s.errors.get(1)).toEqual({ amount: '金額格式不符' })
    // 其他項目的修改保留
    s = edit(s, 0, { note: '保留' })
    s = applyServerError(s, a, 'payload.foo', '無法儲存')
    expect(s.general).toBe('無法儲存')
    expect(s.current).toBe(1)
    s = applyServerError(s, a, 'occurred_on', '日期不可晚於今天')
    expect(s.errors.get(DATE_ID)).toEqual({ occurred_on: '日期不可晚於今天' })
    expect(s.current).toBe(1)
    // 只有索引的路徑：錯誤放在該項目的 '' 鍵（項目層級的訊息）
    s = applyServerError(s, a, 'finance.expenses[2]', '這筆明細無效')
    expect(s.current).toBe(2)
    expect(s.errors.get(2)).toEqual({ '': '這筆明細無效' })
    expect(entry(s, 0).value.note).toBe('保留')
  })
})

// 九種設定 op 在彈窗中改了表單上的值都要算未儲存（欄位清單為空的 op 改比對值本身）
describe('isDirty settings ops', () => {
  const food = { kind: 'food', name: '豆漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: nutrients('40'), source: 'user', looked_up_at: null, units: [] }
  const cases: [string, Record<string, unknown>, (op: Record<string, unknown>) => Record<string, unknown>][] = [
    ['category_create', { op: 'category_create', ref: 'a', kind: 'expense', name: '外食' }, (op) => ({ ...op, name: '外送' })],
    ['category_create（只改上層）', { op: 'category_create', ref: 'a', kind: 'expense', name: '外食', parent_id: '' }, (op) => ({ ...op, parent_id: 'c0' })],
    ['category_rename', { op: 'category_rename', id: 'c1', name: '吃飯' }, (op) => ({ ...op, name: '外食' })],
    ['category_merge', { op: 'category_merge', id: 'c1', into: 'c2' }, (op) => ({ ...op, into: 'c0' })],
    ['category_archive', { op: 'category_archive', id: 'c1' }, (op) => ({ ...op, id: 'c2' })],
    ['budget_rule_create', { op: 'budget_rule_create', expense_category_id: 'c1', budget_id: 'b1', effective_from: '2026-12-01' }, (op) => ({ ...op, effective_from: '2027-01-01' })],
    ['nutrient_target_set', { op: 'nutrient_target_set', nutrient: 'energy', min: null, max: '2400' }, (op) => ({ ...op, max: '2000' })],
    ['food_create', { op: 'food_create', ref: 'f', food }, (op) => ({ ...op, food: { ...food, brand: '統一' } })],
    ['food_create（只改名稱）', { op: 'food_create', ref: 'f', food }, (op) => ({ ...op, food: { ...food, name: '無糖豆漿' } })],
    ['food_update（只改名稱）', { op: 'food_update', id: 'f1', food }, (op) => ({ ...op, food: { ...food, name: '無糖豆漿' } })],
    ['food_update', { op: 'food_update', id: 'f1', food }, (op) => ({ ...op, food: { ...food, base_amount: '200' } })],
    ['food_archive', { op: 'food_archive', id: 'f1' }, (op) => ({ ...op, id: 'f2' })],
  ]
  it.each(cases)('%s：改值後算未儲存，未改不算', (_name, op, change) => {
    const ev = event('settings_change', { settings: { ops: [op], names: {}, refs: {} } })
    const s = open(ev)
    expect(dirty(s, 0)).toBe(false)
    const item = entry(s, 0).value as { op: Record<string, unknown> }
    const next = updateEntry(s, 0, { ...item, op: change(item.op) })
    expect(dirty(next, 0)).toBe(true)
  })
})

describe('updateEntry', () => {
  it('改過的項目清除錯誤，其他項目的錯誤保留', () => {
    let s = validateAll(edit(edit(open(threeExpenses()), 0, { amount: '' }), 1, { amount: '' }), ctx)
    expect(s.errors.has(0) && s.errors.has(1)).toBe(true)
    s = edit(s, 0, { amount: '5' })
    expect(s.errors.has(0)).toBe(false)
    expect(s.errors.get(1)).toEqual({ amount: expect.any(String) })
  })

  it('值原樣存入，不複製', () => {
    const s = open(threeExpenses())
    const v = { ...entry(s, 0).value, amount: '1' }
    expect(entry(updateEntry(s, 0, v), 0).value).toBe(v)
  })

  // R19：新食品改名，引用它且名稱仍是舊名的紀錄一併改名；已自行改名的紀錄與沒引用的紀錄不動
  it('新食品改名時，引用它且名稱相同的飲食紀錄一併改名', () => {
    const ev = event('meal', {
      diet: {
        entries: [
          meal('牛肉麵', '2026-12-08T04:30:00Z', { food_ref: 'ref:n', food_name: '牛肉麵' }),
          meal('大碗牛肉麵', '2026-12-08T04:31:00Z', { food_ref: 'ref:n', food_name: '牛肉麵' }),
          meal('牛肉麵', '2026-12-08T04:32:00Z'),
        ],
        new_foods: [{ ref: 'n', save: true, food: { name: '牛肉麵', brand: '', base_amount: '1', base_unit: '碗', nutrients: nutrients('650') } }],
      },
    })
    const s = open(ev)
    const nf = entry(s, 3).value as { food: Record<string, unknown> }
    const next = updateEntry(s, 3, { ...nf, food: { ...nf.food, name: '紅燒牛肉麵' } })
    expect(entry(next, 0).value).toMatchObject({ name: '紅燒牛肉麵', food: { ref: 'n', name: '紅燒牛肉麵' } })
    expect(entry(next, 1).value).toMatchObject({ name: '大碗牛肉麵', food: { ref: 'n', name: '紅燒牛肉麵' } })
    expect(entry(next, 2).value).toBe(entry(s, 2).value)
    expect(dirty(next, 0)).toBe(true)
  })
})
