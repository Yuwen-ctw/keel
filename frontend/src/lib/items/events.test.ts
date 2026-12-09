import { describe, expect, it } from 'vitest'
import type { Nutrients } from '../diet'
import type { DietEntry, EventDoc } from '../events'
import { normalizeFoodInput } from '../foodForm'
import { adapterFor, cardFoodIds, cardFooter, cardItems, composition, type SheetEntry } from './events'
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
const income = (amount: string, currency = 'TWD') => ({ amount, currency, category_id: 'i1', account_id: 'a1', note: '' })
const allocation = (amount: string, currency?: string) => ({ budget_id: 'b1', kind: 'allocation', amount, note: '', ...(currency ? { currency } : {}) })
const nutrients = (energy: string, protein: string): Nutrients => ({
  energy, protein, fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
})
const meal = (name: string, eatenAt: string, over: Partial<DietEntry> = {}): DietEntry => ({
  eaten_at: eatenAt, meal_tag: 'lunch', name, food_id: null, quantity: '1', unit: '份', nutrients: nutrients('300', '10'),
  source: 'label', note: '', ...over,
})
const currentExpense = {
  amount: '120', currency: 'TWD', merchant: '八方雲集', item: '鍋貼', note: '', category_id: 'c1', tag_ids: [],
  budget_override_id: null, occurred_on: '2026-12-02',
}
// 新增項目（id 由彈窗狀態配給，接在同種類末端）
const added = (id: number, kind: SheetEntry['kind'], value: unknown): SheetEntry => ({
  id, kind, value, initial: null, removed: false, source: null,
})

describe('composition', () => {
  it('composition counts by label', () => {
    const fin = event('general', { finance: { expenses: [expense('1'), expense('2')], incomes: [income('3')] } })
    expect(composition(cardItems(fin, ctx), fin, ctx)).toBe('支出 2・收入 1')

    const amend = event('amendment', {
      finance: {
        amendments: [
          { target: 'expense_line', target_id: 'x1', action: 'update', set: { amount: '1' }, current: currentExpense },
          { target: 'expense_line', target_id: 'x2', action: 'update', set: { note: 'a' }, current: currentExpense },
          { target: 'expense_line', target_id: 'x3', action: 'void', current: currentExpense },
        ],
      },
    })
    expect(composition(cardItems(amend, ctx), amend, ctx)).toBe('修改 2・作廢 1')

    const settings = event('settings_change', {
      settings: {
        ops: [
          { op: 'category_create', kind: 'expense', name: '宵夜' },
          { op: 'nutrient_target_set', nutrient: 'energy', max: '2000' },
        ],
      },
    })
    expect(composition(cardItems(settings, ctx), settings, ctx)).toBe('新增分類 1・營養門檻 1')
  })

  it('batch composition is the change content', () => {
    const batch = event('batch_edit', {
      finance: { target: 'expense_line', changes: { category_id: 'c1', add_tag_ids: ['t1'], remove_tag_ids: ['t2'] }, rows: [] },
    })
    expect(composition(cardItems(batch, ctx), batch, ctx)).toBe('分類 → 生活／吃・加上標籤 #外食・移除標籤 #公司')
    const loading = makeTestCtx({ expenseCats: null, tagCats: null })
    expect(composition([], batch, loading)).toBe('分類 → …・加上標籤 …・移除標籤 …')
  })
})

describe('cardFooter', () => {
  it('salary footer per currency, mismatch marked bad', () => {
    const ok = event('salary', {
      finance: {
        incomes: [income('50000'), income('1000', 'USD')],
        budget_entries: [allocation('30000'), allocation('20000'), allocation('900', 'USD')],
      },
    })
    expect(cardFooter(ok, ctx)).toEqual({
      lines: [
        { text: '預算分配合計 50,000 ／ 收入 50,000', ok: true },
        { text: '預算分配合計 US$900 ／ 收入 US$1,000 不相符', bad: true },
      ],
    })
  })

  it('meal footer sums scaled kcal and protein', () => {
    // 引用食品的紀錄讀回時營養已依份量換算，頁尾直接加總
    const ev = event('meal', {
      diet: {
        entries: [
          meal('豆漿', '2026-12-08T00:00:00Z', { food_id: 'f1', quantity: '2', unit: '杯', nutrients: nutrients('240', '14.5') }),
          meal('蛋餅', '2026-12-08T00:10:00Z', { nutrients: nutrients('300.25', '10.3') }),
        ],
        new_foods: [],
      },
    })
    expect(cardFooter(ev, ctx)).toEqual({ lines: [{ text: '合計 540.3 kcal ・ 蛋白質 24.8 g' }] })
  })

  it('batch footer selected n／m and per-currency totals', () => {
    const row = (id: string, amount: string, currency: string, selected: boolean) => ({
      line_id: id, selected, occurred_on: '2026-12-01', merchant: '', item: '', note: '', amount, currency,
      category_id: 'c1', tag_ids: [], applicable: true,
    })
    const ev = event('batch_edit', {
      finance: {
        target: 'expense_line',
        changes: { category_id: 'c1' },
        rows: [row('l1', '100', 'TWD', true), row('l2', '12.5', 'USD', true), row('l3', '50', 'TWD', false), row('l4', '20', 'TWD', true)],
      },
    })
    expect(cardFooter(ev, ctx)).toEqual({
      lines: [{ text: '已選 3 ／ 4 筆' }, { text: '已選合計 120' }, { text: '已選合計 US$12.50' }],
    })
  })

  it('other kinds have no footer', () => {
    expect(cardFooter(event('general', { finance: { expenses: [expense('1')] } }), ctx)).toBeNull()
  })
})

describe('cardItems', () => {
  it('finance items follow LINE_KINDS order with sheet index', () => {
    const ev = event('general', { finance: { incomes: [income('3')], expenses: [expense('1', '早餐店')] } })
    const items = cardItems(ev, ctx)
    expect(items.map((i) => [i.kind, i.row.main, i.sheetIndex, i.editable])).toEqual([
      ['expense', '早餐店', 0, true],
      ['income', '薪資', 1, true],
    ])
    expect(items[0].fields.find((f) => f.label === '金額')?.text).toBe('1')
    expect(cardItems({ ...ev, status: 'confirmed' }, ctx).every((i) => !i.editable)).toBe(true)
  })

  it('amendment with missing target is not editable but stays in the sheet', () => {
    const ev = event('amendment', {
      finance: {
        amendments: [
          { target: 'expense_line', target_id: 'x1', action: 'update', set: { amount: '65' }, current: currentExpense },
          { target: 'expense_line', target_id: 'x2', action: 'update', set: { amount: '1' } },
        ],
      },
    })
    const items = cardItems(ev, ctx)
    expect(items[0].row.amount).toEqual({ text: '65', was: '120' })
    expect(items[0].fields.find((f) => f.label === '金額')?.text).toBe('65')
    expect(items[1].row.missing).toBe(true)
    expect([items[1].editable, items[1].sheetIndex, items[1].fields]).toEqual([false, 1, []])
  })

  it('meal new foods are sheet items after entries', () => {
    const ev = event('meal', {
      diet: { entries: [meal('豆漿', '2026-12-08T00:00:00Z')], new_foods: [{ ref: 'n1', save: true, food: { name: '燕麥', brand: '' } }] },
    })
    const items = cardItems(ev, ctx)
    expect(items.map((i) => [i.kind, i.sheetIndex, i.editable])).toEqual([['meal_entry', 0, true], ['new_food', 1, true]])
    expect(cardItems({ ...ev, status: 'confirmed' }, ctx)[1].editable).toBe(false)
  })
})

describe('adapters', () => {
  it('batch edit and snapshot revision have no adapter', () => {
    expect(adapterFor(event('batch_edit', {}))).toBeNull()
    expect(adapterFor(event('snapshot_revision', {}))).toBeNull()
  })

  it('finance payload orders by kind and appends new after same kind', () => {
    const ev = event('general', { finance: { expenses: [expense('1')], incomes: [income('3')] } })
    const a = adapterFor(ev)!
    expect([a.hasDate, a.sheetKinds]).toEqual([true, ['expense', 'income', 'budget_entry', 'transfer', 'balance', 'trade']])
    const entries = a.entries(ev)
    expect(entries.map((e) => [e.id, e.kind, e.source])).toEqual([
      [0, 'expense', { group: 'expenses', index: 0 }],
      [1, 'income', { group: 'incomes', index: 0 }],
    ])
    const next = [...entries, added(2, 'expense', expense('9')), added(3, 'transfer', { from_account_id: 'a1', to_account_id: 'a2' })]
    const out = a.payload(ev, next, '2026-12-07')
    expect(out.occurred_on).toBe('2026-12-07')
    expect(out.payload.finance).toEqual({
      expenses: [expense('1'), expense('9')],
      incomes: [income('3')],
      transfers: [{ from_account_id: 'a1', to_account_id: 'a2' }],
    })
    expect(a.payload(ev, entries, null).occurred_on).toBe('2026-12-08')
  })

  it('locates backend error after removal and addition', () => {
    const ev = event('general', { finance: { expenses: [expense('1'), expense('2'), expense('3')] } })
    const a = adapterFor(ev)!
    const entries = a.entries(ev)
    entries[0] = { ...entries[0], removed: true }
    const next = [...entries, added(3, 'expense', expense('4'))]
    // 送出的支出為 [第 2 筆, 第 3 筆, 新增]
    expect((a.payload(ev, next, null).payload.finance as { expenses: unknown[] }).expenses).toHaveLength(3)
    expect(a.locate('finance.expenses[2].amount', next)).toEqual({ id: 3, field: 'amount' })
    expect(a.locate('expenses[0].tag_ids[1]', next)).toEqual({ id: 1, field: 'tag_ids' })
    expect(a.locate('occurred_on', next)).toEqual({ id: -1, field: 'occurred_on' })
    // 只有索引的路徑歸到項目（欄位為 ''），與其他轉接器一致
    expect(a.locate('finance.expenses[2]', next)).toEqual({ id: 3, field: '' })
  })

  it('meal occurred_on follows first entry after removal', () => {
    const ev = event('meal', {
      diet: {
        entries: [meal('蛋餅', '2026-12-07T16:30:00Z'), meal('便當', '2026-12-06T04:00:00Z')],
        new_foods: [{ ref: 'n1', save: true, food: { name: '燕麥', brand: '' } }],
      },
    })
    const a = adapterFor(ev)!
    expect([a.hasDate, a.sheetKinds]).toEqual([false, ['meal_entry']])
    const entries = a.entries(ev)
    // 表單值為 MealFormValue（台北本地時間）
    expect(entries[0].value.eaten_at).toBe('2026-12-08T00:30')
    expect(a.payload(ev, entries, null).occurred_on).toBe('2026-12-08')
    const removed = entries.map((e, i) => (i === 0 ? { ...e, removed: true } : e))
    const out = a.payload(ev, removed, null)
    expect(out.occurred_on).toBe('2026-12-06')
    const diet = out.payload.diet as { entries: DietEntry[]; new_foods: unknown[] }
    expect(diet.entries.map((e) => e.name)).toEqual(['便當'])
    expect(diet.new_foods).toEqual([{ ref: 'n1', save: true, food: { name: '燕麥', brand: '' } }])
    // 改第一筆的時間也重新計算
    const moved = entries.map((e, i) => (i === 0 ? { ...e, value: { ...e.value, eaten_at: '2026-12-05T08:00' } } : e))
    expect(a.payload(ev, moved, null).occurred_on).toBe('2026-12-05')
  })

  it('meal new foods are sheet entries; edit and removal rebuild new_foods', () => {
    const oats = { ref: 'n1', save: true, food: { name: '燕麥', brand: '' } }
    const milk = { ref: 'n2', save: false, food: { name: '鮮奶', brand: '光泉', base_amount: '100', base_unit: 'ml' } }
    const tea = { ref: 'n3', save: true, food: { name: '紅茶', brand: '' } }
    const ev = event('meal', { diet: { entries: [meal('早餐', '2026-12-08T00:00:00Z')], new_foods: [oats, milk, tea] } })
    const a = adapterFor(ev)!
    expect(a.sheetKinds).toEqual(['meal_entry'])
    const entries = a.entries(ev)
    expect(entries.slice(1).map((e) => [e.id, e.kind, e.source, e.value])).toEqual([
      [1, 'new_food', { group: 'new_foods', index: 0 }, oats],
      [2, 'new_food', { group: 'new_foods', index: 1 }, milk],
      [3, 'new_food', { group: 'new_foods', index: 2 }, tea],
    ])
    // 沒改照原內容
    expect((a.payload(ev, entries, null).payload.diet as { new_foods: unknown[] }).new_foods).toEqual([oats, milk, tea])
    // 移除第一個、修改第三個
    const next = entries.map((e) =>
      e.id === 1 ? { ...e, removed: true } : e.id === 3 ? { ...e, value: { ...e.value, save: false, food: { ...e.value.food, name: '奶茶' } } } : e,
    )
    const diet = a.payload(ev, next, null).payload.diet as { entries: unknown[]; new_foods: unknown[] }
    expect(diet.entries).toHaveLength(1)
    // 有改的新食品經與設定變更食品 op 相同的整理（foodInputFromForm）
    expect(diet.new_foods).toEqual([milk, { ref: 'n3', save: false, food: normalizeFoodInput({ name: '奶茶', brand: '' }) }])
    // 送出的 new_foods 為 [鮮奶, 奶茶]：索引 1 對到奶茶
    expect(a.locate('diet.new_foods[1].name', next)).toEqual({ id: 3, field: 'name' })
    expect(a.locate('diet.new_foods[0].food.nutrients.energy', next)).toEqual({ id: 2, field: 'energy' })
    expect(a.locate('diet.new_foods[0].food.base_unit', next)).toEqual({ id: 2, field: 'base_unit' })
    expect(a.locate('diet.new_foods[2].name', next)).toBeNull()
  })

  it('edited new food is trimmed and defaulted the same way as settings food ops', () => {
    const milk = { ref: 'n1', save: true, food: { kind: 'food', name: '鮮奶', brand: '光泉', base_amount: '100', base_unit: 'ml', nutrients: nutrients('60', '3'), source: 'label', looked_up_at: null, units: [] } }
    const ev = event('meal', { diet: { entries: [meal('早餐', '2026-12-08T00:00:00Z')], new_foods: [milk] } })
    const a = adapterFor(ev)!
    const entries = a.entries(ev)
    const raw = { ...milk.food, name: ' 低脂鮮奶 ', brand: '光泉 ', base_amount: ' 200', nutrients: { ...milk.food.nutrients, energy: ' 45 ', sugar: '' }, units: [{ name: ' 瓶 ', amount: ' 290 ' }] }
    const next = entries.map((e) => (e.id === 1 ? { ...e, value: { ...e.value, food: raw } } : e))
    const [nf] = (a.payload(ev, next, null).payload.diet as { new_foods: { food: Record<string, unknown> }[] }).new_foods
    expect(nf.food).toEqual(normalizeFoodInput(raw as never))
    expect(nf.food).toMatchObject({ name: '低脂鮮奶', brand: '光泉', base_amount: '200', units: [{ name: '瓶', amount: '290' }] })
    expect(nf.food.nutrients).toMatchObject({ energy: '45', sugar: '0' })
  })

  it('meal payload converts form values back to draft entries', () => {
    const ev = event('meal', { diet: { entries: [meal('蛋餅', '2026-12-08T00:00:00Z')], new_foods: [] } })
    const a = adapterFor(ev)!
    const entries = a.entries(ev)
    const edited = [{ ...entries[0], value: { ...entries[0].value, name: '起司蛋餅', nutrients: { ...entries[0].value.nutrients, energy: '350' } } }]
    const [e] = (a.payload(ev, edited, null).payload.diet as { entries: DietEntry[] }).entries
    expect(e).toMatchObject({ name: '起司蛋餅', eaten_at: '2026-12-08T08:00:00+08:00', source: 'user' })
    expect(e.nutrients.energy).toBe('350')
    expect(a.locate('diet.entries[0].nutrients.energy', edited)).toEqual({ id: 0, field: 'energy' })
    expect(a.locate('diet.entries[0].name', edited)).toEqual({ id: 0, field: 'name' })
  })

  // 引用的錯誤（例如移除了仍被引用的新食品）顯示在品名欄（引用欄位），不被吞掉
  it('meal food reference errors go to the name field', () => {
    const ev = event('meal', { diet: { entries: [meal('蛋餅', '2026-12-08T00:00:00Z')], new_foods: [] } })
    const a = adapterFor(ev)!
    const entries = a.entries(ev)
    expect(a.locate('diet.entries[0].food_ref', entries)).toEqual({ id: 0, field: 'name' })
    expect(a.locate('entries[0].food_id', entries)).toEqual({ id: 0, field: 'name' })
    const amendEv = event('meal_amendment', { diet: { amendments: [{ target_id: 't', set: {}, current: meal('蛋餅', '2026-12-08T00:00:00Z'), preview: meal('蛋餅', '2026-12-08T00:00:00Z') }] } })
    const m = adapterFor(amendEv)!
    expect(m.locate('diet.amendments[0].set.food_id', m.entries(amendEv))).toEqual({ id: 0, field: 'name' })
  })

  it('amendment payload strips current/before/preview', () => {
    const ev = event('amendment', {
      finance: {
        amendments: [
          { target: 'expense_line', target_id: 'x1', action: 'update', set: { amount: '65' }, current: currentExpense },
          { target: 'expense_line', target_id: 'x2', action: 'void', current: currentExpense },
        ],
      },
    })
    const a = adapterFor(ev)!
    expect([a.hasDate, a.sheetKinds]).toEqual([false, null])
    const entries = a.entries(ev)
    expect(entries[0]).toMatchObject({ kind: 'expense', target: currentExpense, void: false })
    expect(entries[0].value.amount).toBe('65')
    expect(entries[1].void).toBe(true)
    const edited = [{ ...entries[0], value: { ...entries[0].value, amount: '120', note: '折價券' } }, entries[1]]
    expect(a.payload(ev, edited, null)).toEqual({
      occurred_on: '2026-12-08',
      payload: {
        finance: {
          amendments: [
            { target: 'expense_line', target_id: 'x1', action: 'update', set: { note: '折價券' } },
            { target: 'expense_line', target_id: 'x2', action: 'void', set: undefined },
          ],
        },
      },
    })
    expect(a.locate('finance.amendments[0].set.amount', [{ ...edited[0], removed: true }, edited[1]])).toEqual({ id: 1, field: 'amount' })
  })

  it('meal amendment payload sends target_id, set and void only', () => {
    const current = meal('蛋餅', '2026-12-08T00:00:00Z', { id: 'm1', food_name: null })
    const preview = { ...current, quantity: '2', nutrients: nutrients('600', '20') }
    const ev = event('meal_amendment', {
      diet: {
        amendments: [
          { target_id: 'm1', set: { quantity: '2' }, current, preview },
          { target_id: 'm2', void: true, current },
        ],
      },
    })
    const a = adapterFor(ev)!
    const entries = a.entries(ev)
    expect(entries[0].value.quantity).toBe('2')
    const edited = [{ ...entries[0], value: { ...entries[0].value, note: '加蛋' } }, entries[1]]
    expect(a.payload(ev, edited, null).payload).toEqual({
      diet: {
        amendments: [
          { target_id: 'm1', set: { quantity: '2', note: '加蛋' }, void: undefined },
          { target_id: 'm2', set: undefined, void: true },
        ],
      },
    })
    expect(a.locate('diet.amendments[0].set.quantity', edited)).toEqual({ id: 0, field: 'quantity' })
  })

  it('settings payload sends ops only', () => {
    const ev = event('settings_change', {
      settings: {
        ops: [
          { op: 'nutrient_target_set', nutrient: 'energy', max: '2400' },
          { op: 'category_rename', id: 'c1', name: '午餐' },
        ],
        names: { c1: '吃' },
        before: { '0': { min: null, max: '2500' } },
      },
    })
    const a = adapterFor(ev)!
    expect([a.hasDate, a.sheetKinds]).toEqual([false, null])
    const entries = a.entries(ev)
    expect(entries.map((e) => e.kind)).toEqual(['op:nutrient_target_set', 'op:category_rename'])
    const edited = [{ ...entries[0], value: { ...entries[0].value, op: { ...entries[0].value.op, max: ' 2000 ' } } }, entries[1]]
    expect(a.payload(ev, edited, null).payload).toEqual({
      settings: {
        ops: [
          { op: 'nutrient_target_set', nutrient: 'energy', max: '2000' },
          { op: 'category_rename', id: 'c1', name: '午餐' },
        ],
      },
    })
    expect(a.locate('ops[1].name', edited)).toEqual({ id: 1, field: 'name' })
    expect(a.locate('settings.ops[0].food.nutrients.energy', edited)).toEqual({ id: 0, field: 'nutrients.energy' })
  })

  it('settings with an unknown op cannot be edited', () => {
    expect(adapterFor(event('settings_change', { settings: { ops: [{ op: 'metric_create' }] } }))).toBeNull()
  })

  it('unknown field path returns null', () => {
    const ev = event('general', { finance: { expenses: [expense('1')] } })
    const a = adapterFor(ev)!
    const entries = a.entries(ev)
    expect(a.locate('payload.note', entries)).toBeNull()
    expect(a.locate('finance.expenses[5].amount', entries)).toBeNull()
    expect(a.locate('finance.amendments[0].set.amount', entries)).toBeNull()
    const mealEv = event('meal', { diet: { entries: [meal('a', '2026-12-08T00:00:00Z')], new_foods: [] } })
    const m = adapterFor(mealEv)!
    expect(m.locate('diet.new_foods[0].food.name', m.entries(mealEv))).toBeNull()
    expect(m.locate('occurred_on', m.entries(mealEv))).toBeNull()
  })
})

describe('cardFoodIds', () => {
  it('設定變更草稿：修改食品的 id 與食材中的食品（不含同草稿的 ref:）', () => {
    const ev = event('settings_change', {
      settings: {
        ops: [
          { op: 'food_update', id: 'f1', food: { name: '豆漿', ingredients: [{ food_id: 'f2' }, { food_id: 'ref:a' }] } },
          { op: 'food_create', ref: 'a', food: { name: '早餐', ingredients: [{ food_id: 'f3' }] } },
          { op: 'food_archive', id: 'f9' },
        ],
      },
    })
    expect(cardFoodIds(ev).sort()).toEqual(['f1', 'f2', 'f3'])
  })

  it('已套用的設定變更不讀目前食品，只讀食材名稱', () => {
    const ev = event('settings_change', { settings: { ops: [{ op: 'food_update', id: 'f1', food: { name: '豆漿' } }] } }, { status: 'confirmed' })
    expect(cardFoodIds(ev)).toEqual([])
  })

  it('飲食：引用食品但沒有附名稱的紀錄', () => {
    const ev = event('meal', {
      diet: { entries: [meal('a', '2026-12-08T12:00:00+08:00', { food_id: 'f1' }), meal('b', '2026-12-08T12:00:00+08:00', { food_id: 'f2', food_name: '米漿' })] },
    })
    expect(cardFoodIds(ev)).toEqual(['f1'])
  })

  it('飲食修改提案：目前內容沒有名稱的引用，與預覽換成的食品', () => {
    const ev = event('meal_amendment', {
      diet: {
        amendments: [
          { target_id: 'x', set: { food_id: 'f2' }, current: { food_id: 'f1' }, preview: { food_id: 'f2' } },
          { target_id: 'y', set: {}, current: { food_id: 'f3', food_name: '飯糰' }, preview: { food_id: 'f3' } },
        ],
      },
    })
    expect(cardFoodIds(ev).sort()).toEqual(['f1', 'f2'])
  })
})
