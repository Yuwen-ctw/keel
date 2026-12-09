import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
const searchMock = vi.fn()
vi.mock('../lib/diet', async (orig) => ({
  ...(await orig<typeof import('../lib/diet')>()),
  searchFoods: (...a: unknown[]) => searchMock(...a),
}))

import ItemSheet from './ItemSheet.vue'
import sheetSource from './Sheet.vue?raw'
import ExpenseFields from './fields/ExpenseFields.vue'
import { ApiError } from '../lib/api'
import { resetCatalog } from '../lib/catalog'
import type { Food } from '../lib/diet'
import { forgetInstruments } from '../lib/instrumentCache'

// ---- 資料 ----

const nut = (energy: string, protein = '10') => ({
  energy, protein, fat: '5', saturated_fat: '1', trans_fat: '0', carbohydrate: '40', sugar: '3', sodium: '200', fiber: '2',
})
const exp = (amount: string, over: Record<string, unknown> = {}) => ({
  amount, currency: 'TWD', merchant: '', item: '', note: '', category_id: 'cat1', tag_ids: [], budget_override_id: null, ...over,
})
const ev = (kind: string, payload: Record<string, unknown>, over: Record<string, unknown> = {}) => ({
  id: 'e1', kind, status: 'draft', occurred_on: '2026-12-08', note: '備註', source: { type: 'chat', ref: 'c1' }, payload, ...over,
})
const threeExpenses = () => ev('general', { finance: { expenses: [exp('100', { merchant: 'A' }), exp('200', { merchant: 'B' }), exp('300', { merchant: 'C' })] } })
const meal = (name: string, at: string, over: Record<string, unknown> = {}) => ({
  eaten_at: at, meal_tag: 'lunch', name, food_id: null, quantity: '1', unit: '碗', nutrients: nut('650'), source: 'estimate', note: '', ...over,
})
const mealEvent = () =>
  ev('meal', {
    diet: {
      entries: [meal('牛肉麵', '2026-12-08T12:30:00+08:00'), meal('豆漿', '2026-12-08T12:40:00+08:00', { meal_tag: 'snack' })],
      new_foods: [],
    },
  })
const target = (over: Record<string, unknown> = {}) => ({ ...exp('75', { merchant: '路易莎', item: '拿鐵' }), occurred_on: '2026-12-02', ...over })

type Handler = (method: string, body?: unknown) => unknown
const budgets = [
  { id: 'bud1', kind: 'budget', name: '日常', parent_id: null, status: 'active', merged_into: null },
  { id: 'budusd', kind: 'budget', name: '美元', parent_id: null, status: 'active', merged_into: null, currency: 'USD' },
]
function route(overrides: Record<string, Handler> = {}) {
  apiMock.mockImplementation(async (method: string, path: string, body?: unknown) => {
    if (overrides[path]) return overrides[path](method, body)
    if (path.startsWith('/v1/categories?kind=expense'))
      return { items: [{ id: 'cat1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null }] }
    if (path.startsWith('/v1/categories?kind=budget')) return { items: budgets }
    if (path.startsWith('/v1/categories?kind=income'))
      return { items: [{ id: 'inc1', kind: 'income', name: '薪資', parent_id: null, status: 'active', merged_into: null }] }
    if (path.startsWith('/v1/categories?kind=tag')) return { items: [] }
    if (path.startsWith('/v1/accounts'))
      return {
        items: [
          { id: 'acc-usd', name: '美股帳戶', currency: 'USD', status: 'active', type: 'brokerage' },
          { id: 'acc-twd', name: '玉山', currency: 'TWD', status: 'active', type: 'bank' },
        ],
      }
    if (path === '/v1/instruments') return { items: [] }
    throw new Error('unexpected ' + method + ' ' + path)
  })
}
const puts = () => apiMock.mock.calls.filter((c) => c[0] === 'PUT')
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const putBody = (i = 0) => puts()[i][2] as any

// ---- 掛載與查詢 ----

function mountSheet(event: Record<string, unknown>, start = 0) {
  const w: VueWrapper = mount(ItemSheet, {
    props: {
      modelValue: true,
      event,
      start,
      'onUpdate:modelValue': (v: boolean) => w.setProps({ modelValue: v }),
    } as never,
    attachTo: document.body,
  })
  onTestFinished(() => w.unmount())
  return w
}
const open = async (event: Record<string, unknown>, start = 0) => {
  const w = mountSheet(event, start)
  await flushPromises()
  return w
}
const $ = <T extends Element = HTMLElement>(sel: string) => document.body.querySelector<T>(sel)
const $$ = <T extends Element = HTMLElement>(sel: string) => [...document.body.querySelectorAll<T>(sel)]
const tabs = () => $$<HTMLButtonElement>('[role="tab"]')
const currentTab = () => tabs().findIndex((t) => t.getAttribute('aria-selected') === 'true')
const button = (text: string) => $$<HTMLButtonElement>('button').find((b) => b.textContent?.trim() === text)
const click = async (el: HTMLElement | undefined | null) => {
  el!.click()
  await flushPromises()
}
const input = (name: string) => $<HTMLInputElement>(`.panel input[name="${name}"]`)!
const setInput = async (name: string, value: string) => {
  const el = input(name)
  el.value = value
  el.dispatchEvent(new Event('input'))
  await flushPromises()
}
const setSelect = async (name: string, value: string) => {
  const el = $<HTMLSelectElement>(`.sheet-body select[name="${name}"]`)!
  el.value = value
  el.dispatchEvent(new Event('change'))
  await flushPromises()
}
const saveButton = () => $$<HTMLButtonElement>('.sheet-foot button').at(-1)!
const isOpen = (w: VueWrapper) => (w.props() as { modelValue: boolean }).modelValue
const field = (label: string) => $$('.sheet-body .ff').find((f) => f.querySelector('.lbl')?.textContent?.startsWith(label))!

beforeEach(() => {
  apiMock.mockReset()
  searchMock.mockReset()
  resetCatalog()
  forgetInstruments()
  document.body.innerHTML = ''
})

describe('ItemSheet（規格 5.2）', () => {
  it('opens full with three tabs', async () => {
    route()
    await open(threeExpenses())
    expect($('.panel')!.classList.contains('full')).toBe(true)
    expect($('[role="dialog"]')!.getAttribute('aria-label')).toBe('修改 · 記帳')
    expect(tabs()).toHaveLength(3)
    expect(currentTab()).toBe(0)
    expect(tabs()[0].getAttribute('aria-label')).toBe('第 1 項 支出 A')
    expect(input('amount').value).toBe('100')
    expect(input('occurred_on').value).toBe('2026-12-08')
  })

  it('switch keeps edits, height fixed', async () => {
    route()
    await open(threeExpenses())
    await setInput('amount', '150')
    await click(tabs()[1])
    expect(input('amount').value).toBe('200')
    await click(tabs()[0])
    expect(input('amount').value).toBe('150')
    expect(tabs()[0].querySelector('[data-testid="dot-dirty"]')).not.toBeNull()
    expect(tabs()[1].querySelector('[data-testid="dot-dirty"]')).toBeNull()
    // 高度不依內容：滿版面板固定為可視高度，內容區（.sheet-body）在中間伸縮並自己捲動。
    // jsdom 不做版面計算（offsetHeight、getComputedStyle 的高度都是 0 或未套用 scoped 樣式），
    // 量不到實際高度，所以改以 Sheet.vue 原始碼中的樣式規則斷言
    expect($('.panel.full .sheet-body')).not.toBeNull()
    const css = sheetSource
    expect(css).toMatch(/\.panel\.full \{\s*height: 100dvh;\s*max-height: 100dvh;/)
    expect(css).toMatch(/\.body \{\s*flex: 1 1 auto;\s*min-height: 0;\s*overflow-y: auto;/)
    expect(css).toMatch(/\.sheet-head \{\s*flex: none;/)
    expect(css).toMatch(/\.sheet-foot \{\s*flex: none;/)
  })

  it('save n items in one PUT', async () => {
    route({ '/v1/events/e1': () => ({}) })
    const w = await open(threeExpenses())
    await setInput('amount', '150')
    await click(tabs()[2])
    await setInput('amount', '350')
    expect(saveButton().textContent?.trim()).toBe('儲存 2 項變更')
    await click(saveButton())
    expect(puts()).toHaveLength(1)
    const body = putBody()
    expect(body).toMatchObject({ kind: 'general', note: '備註', source: { type: 'chat', ref: 'c1' }, occurred_on: '2026-12-08' })
    expect(body.payload.finance.expenses.map((x: { amount: string }) => x.amount)).toEqual(['150', '200', '350'])
    expect(w.emitted('saved')).toHaveLength(1)
    expect(isOpen(w)).toBe(false)
  })

  it('plus menu six kinds', async () => {
    route()
    await open(ev('general', { finance: { expenses: [exp('100')], incomes: [{ amount: '5', currency: 'TWD', category_id: 'inc1', account_id: null, note: '' }] } }))
    expect($('[role="menu"]')).toBeNull()
    await click($('button[aria-label="新增項目"]'))
    expect($$('[role="menuitem"]').map((b) => b.textContent?.trim())).toEqual(['支出', '收入', '預算異動', '轉移', '餘額', '投資交易'])
    await click($$('[role="menuitem"]')[0])
    expect($('[role="menu"]')).toBeNull()
    // 新支出接在支出的末端（收入之前），並切到新項目
    expect(tabs()).toHaveLength(3)
    expect(currentTab()).toBe(1)
    expect(tabs()[1].getAttribute('aria-label')).toMatch(/^第 2 項 支出/)
    expect(input('amount').value).toBe('')
  })

  it('meal plus adds directly', async () => {
    route()
    await open(mealEvent())
    expect($('[role="dialog"]')!.getAttribute('aria-label')).toBe('修改 · 飲食')
    expect($('input[name="occurred_on"]')).toBeNull()
    await click($('button[aria-label="新增項目"]'))
    expect($('[role="menu"]')).toBeNull()
    expect(tabs()).toHaveLength(3)
    expect(currentTab()).toBe(2)
    expect(input('eaten_at').value).toBe('2026-12-08T12:40')
    expect($<HTMLSelectElement>('.sheet-body select[name="meal_tag"]')!.value).toBe('snack')
  })

  it('no plus for amendments and settings', async () => {
    route()
    const a = mountSheet(ev('amendment', { finance: { amendments: [{ target: 'expense_line', target_id: 'x', action: 'update', set: { amount: '65' }, current: target() }] } }))
    await flushPromises()
    expect($('button[aria-label="新增項目"]')).toBeNull()
    expect($('input[name="occurred_on"]')).toBeNull()
    a.unmount()
    await open(ev('settings_change', { settings: { ops: [{ op: 'category_rename', id: 'cat1', name: '吃飯' }], names: { cat1: '餐飲' } } }))
    expect($('button[aria-label="新增項目"]')).toBeNull()
    expect($('[role="dialog"]')!.getAttribute('aria-label')).toBe('修改 · 設定變更')
  })

  it('remove disabled at one', async () => {
    route({ '/v1/events/e1': () => ({}) })
    await open(ev('general', { finance: { expenses: [exp('100'), exp('200')] } }))
    expect(button('移除這一項')!.disabled).toBe(false)
    await click(button('移除這一項'))
    expect(tabs()).toHaveLength(1)
    expect(button('移除這一項')!.disabled).toBe(true)
    expect(saveButton().textContent?.trim()).toBe('儲存 1 項變更')
    await click(saveButton())
    expect(putBody().payload.finance.expenses.map((x: { amount: string }) => x.amount)).toEqual(['200'])
  })

  it('amend field restore', async () => {
    route({ '/v1/events/e1': () => ({}) })
    await open(ev('amendment', { finance: { amendments: [{ target: 'expense_line', target_id: 'x', action: 'update', set: { amount: '65', note: '' }, current: target() }] } }))
    // 原紀錄以列呈現（含日期）
    expect($('.target .main')!.textContent).toBe('路易莎 · 拿鐵')
    expect($('.target .meta strong')!.textContent).toBe('12/02')
    const amount = field('金額')
    expect(amount.classList.contains('changed')).toBe(true)
    expect(amount.querySelector('.orig-text')!.textContent).toBe('原本：75')
    await click(amount.querySelector<HTMLButtonElement>('.restore'))
    expect(field('金額').classList.contains('changed')).toBe(false)
    await setInput('note', '折價券')
    await click(saveButton())
    expect(putBody().payload.finance.amendments).toEqual([{ target: 'expense_line', target_id: 'x', action: 'update', set: { note: '折價券' } }])
  })

  it('amendment reverted to the original record: item error, no PUT', async () => {
    route({ '/v1/events/e1': () => ({}) })
    await open(ev('amendment', { finance: { amendments: [{ target: 'expense_line', target_id: 'x', action: 'update', set: { amount: '65' }, current: target() }] } }))
    await click(field('金額').querySelector<HTMLButtonElement>('.restore'))
    await click(saveButton())
    expect(puts()).toHaveLength(0)
    expect($('.sheet-body')!.textContent).toContain('這一項沒有要修改的欄位，請移除這一項')
  })

  it('meal amendment reverted to the original record: item error, no PUT', async () => {
    route({ '/v1/events/e1': () => ({}) })
    const cur = meal('牛肉麵', '2026-12-01T12:30:00+08:00')
    await open(ev('meal_amendment', { diet: { amendments: [{ target_id: 'm1', set: { quantity: '2' }, void: false, current: cur, preview: { ...cur, quantity: '2', nutrients: nut('1300') } }] } }))
    await setInput('quantity', '1')
    await click(saveButton())
    expect(puts()).toHaveLength(0)
    expect($('.sheet-body')!.textContent).toContain('這一項沒有要修改的欄位，請移除這一項')
  })

  it('void shows notice only', async () => {
    route()
    await open(ev('amendment', { finance: { amendments: [
      { target: 'expense_line', target_id: 'x', action: 'void', set: {}, current: target() },
      { target: 'expense_line', target_id: 'y', action: 'update', set: { amount: '1' }, current: target() },
    ] } }))
    expect(tabs()[0].getAttribute('aria-label')).toBe('第 1 項 作廢支出 路易莎 · 拿鐵')
    expect($('.void-box')!.textContent).toBe('這一項會作廢這筆紀錄')
    expect($('.target .main')!.textContent).toBe('路易莎 · 拿鐵')
    expect($$('.sheet-body input, .sheet-body select')).toHaveLength(0)
  })

  it('discard confirm', async () => {
    route()
    const w = await open(threeExpenses())
    // 沒有修改時直接關閉
    await click(button('取消'))
    expect(isOpen(w)).toBe(false)
    await w.setProps({ modelValue: true })
    await flushPromises()
    await setInput('amount', '1')
    await click(button('取消'))
    expect(isOpen(w)).toBe(true)
    expect($('[role="alertdialog"]')!.textContent).toContain('放棄 1 項未儲存的修改？')
    await click(button('繼續修改'))
    expect($('[role="alertdialog"]')).toBeNull()
    expect(input('amount').value).toBe('1')
    // ✕、背景同樣詢問
    await click($('button[aria-label="關閉"]'))
    expect(isOpen(w)).toBe(true)
    expect($('[role="alertdialog"]')).not.toBeNull()
    await click(button('繼續修改'))
    await click($('[data-testid="sheet-backdrop"]'))
    expect(isOpen(w)).toBe(true)
    await click(button('放棄'))
    expect(isOpen(w)).toBe(false)
  })

  it('client validation', async () => {
    route()
    await open(threeExpenses())
    await click(tabs()[2])
    await setInput('amount', '')
    await click(tabs()[0])
    await click(saveButton())
    expect(puts()).toHaveLength(0)
    expect(currentTab()).toBe(2)
    expect(tabs()[2].querySelector('[data-testid="dot-error"]')).not.toBeNull()
    expect(field('金額').querySelector('.err')!.textContent).toBeTruthy()
  })

  it('server error routing', async () => {
    route({
      '/v1/events/e1': (m) => {
        if (m === 'PUT') throw new ApiError(422, 'invalid', '金額不得為 0', 'finance.expenses[1].amount')
        return {}
      },
    })
    const w = await open(threeExpenses())
    await setInput('amount', '111')
    await click(tabs()[1])
    await setInput('amount', '0')
    await click(tabs()[0])
    await click(saveButton())
    expect(isOpen(w)).toBe(true)
    expect(currentTab()).toBe(1)
    expect(field('金額').querySelector('.err')!.textContent).toBe('金額不得為 0')
    expect(tabs()[1].querySelector('[data-testid="dot-error"]')).not.toBeNull()
    await click(tabs()[0])
    expect(input('amount').value).toBe('111')
    // 沒有對應欄位的錯誤顯示在頁尾上方
    apiMock.mockImplementation(async (m: string) => {
      if (m === 'PUT') throw new ApiError(422, 'invalid', '內容有誤', 'payload.something')
      return {}
    })
    await click(saveButton())
    expect($('.sheet-foot .general')!.textContent).toBe('內容有誤')
  })

  it('busy disables all', async () => {
    let resolve!: (v: unknown) => void
    route({ '/v1/events/e1': (m) => (m === 'PUT' ? new Promise((r) => (resolve = r)) : {}) })
    const w = await open(ev('general', { finance: { expenses: [exp('100'), exp('200')] } }))
    await setInput('amount', '150')
    await click(saveButton())
    expect(saveButton().textContent?.trim()).toBe('儲存中…')
    for (const el of $$<HTMLInputElement>('.sheet-body input, .sheet-body select')) expect(el.disabled, el.name).toBe(true)
    expect(input('occurred_on').disabled).toBe(true)
    for (const t of tabs()) expect(t.disabled).toBe(true)
    expect($<HTMLButtonElement>('button[aria-label="新增項目"]')!.disabled).toBe(true)
    for (const t of ['移除這一項', '取消', '儲存中…']) expect(button(t)!.disabled, t).toBe(true)
    // 儲存中不可關閉
    await click($('button[aria-label="關閉"]'))
    await click($('[data-testid="sheet-backdrop"]'))
    expect(isOpen(w)).toBe(true)
    expect($('[role="alertdialog"]')).toBeNull()
    resolve({})
    await flushPromises()
    expect(isOpen(w)).toBe(false)
  })

  it('stale draft closes', async () => {
    route({
      '/v1/events/e1': (m) => {
        if (m === 'PUT') throw new ApiError(409, 'conflict', '草稿已確認')
        return { ...threeExpenses(), status: 'confirmed' }
      },
    })
    const w = await open(threeExpenses())
    await setInput('amount', '150')
    await click(saveButton())
    expect(w.emitted('stale')).toHaveLength(1)
    expect(isOpen(w)).toBe(false)
  })

  it('conflict 但仍是草稿：訊息留在彈窗，修改保留', async () => {
    route({
      '/v1/events/e1': (m) => {
        if (m === 'PUT') throw new ApiError(409, 'conflict', '提案目標已變動')
        return threeExpenses()
      },
    })
    const w = await open(threeExpenses())
    await setInput('amount', '150')
    await click(saveButton())
    expect(isOpen(w)).toBe(true)
    expect(w.emitted('stale')).toBeUndefined()
    expect($('.sheet-foot .general')!.textContent).toBe('提案目標已變動')
    expect(input('amount').value).toBe('150')
  })

  it('budget clears on currency switch after load', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    route({
      '/v1/categories?kind=budget': async () => {
        await gate
        return { items: budgets }
      },
    })
    const w = await open(ev('general', { finance: { expenses: [exp('10', { currency: 'USD', budget_override_id: 'budusd' })] } }))
    const budget = () => (w.findComponent(ExpenseFields).props('modelValue') as { budget_override_id: string | null }).budget_override_id
    await setSelect('currency', 'TWD')
    // 預算清單載入前不清除
    expect(budget()).toBe('budusd')
    release()
    await flushPromises()
    expect(budget()).toBeNull()
  })

  it('transfer amendment accounts readonly', async () => {
    route()
    await open(ev('amendment', { finance: { amendments: [{
      target: 'transfer', target_id: 't', action: 'update', set: { amount_from: '200' },
      current: { from_account_id: 'acc-twd', to_account_id: 'acc-usd', amount_from: '100', amount_to: '3', fx_rate: null, note: '', occurred_on: '2026-12-01' },
    }] } }))
    expect($<HTMLSelectElement>('.sheet-body select[name="from_account_id"]')!.disabled).toBe(true)
    expect($<HTMLSelectElement>('.sheet-body select[name="to_account_id"]')!.disabled).toBe(true)
    expect(input('amount_from').disabled).toBe(false)
    expect(input('note').disabled).toBe(false)
  })

  it('預算異動修改提案：預算選單只列與目前預算同幣別者，類型唯讀', async () => {
    route()
    await open(ev('amendment', { finance: { amendments: [{
      target: 'budget_entry', target_id: 'b', action: 'update', set: {},
      current: { budget_id: 'bud1', kind: 'allocation', amount: '100', note: '', occurred_on: '2026-12-01' },
    }] } }))
    const options = [...$<HTMLSelectElement>('.sheet-body select[name="budget_id"]')!.options].map((o) => o.value)
    expect(options).toEqual(['bud1'])
    expect($<HTMLSelectElement>('.sheet-body select[name="kind"]')!.disabled).toBe(true)
  })

  it('meal amendment switch food sends set.food_id', async () => {
    vi.useFakeTimers()
    onTestFinished(() => {
      vi.useRealTimers()
    })
    route({ '/v1/events/e1': () => ({}) })
    const cur = meal('牛肉麵', '2026-12-01T12:30:00+08:00', { quantity: '1', unit: '碗' })
    await open(ev('meal_amendment', { diet: { amendments: [{ target_id: 'm1', set: {}, void: false, current: cur, preview: cur }] } }))
    const food: Food = {
      id: 'f2', kind: 'food', owner: 'me', name: '無糖豆漿', aliases: '', category: '', description: '', brand: '統一',
      base_amount: '100', base_unit: 'ml', nutrients: nut('35', '3'), source: 'user', looked_up_at: null,
      status: 'active', units: [{ name: '瓶', amount: '400' }], ingredients: [],
    }
    searchMock.mockResolvedValue({ foods: [food], hasMore: false })
    // 在品名欄輸入 @關鍵字，從搜尋清單選取食品
    await setInput('name', '@豆漿')
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    await click($('[role="option"]'))
    // 單位不在食品中：改為食品基準量；營養依新食品與份量重算，鎖定顯示
    expect(input('quantity').value).toBe('100')
    expect(input('nutrient_energy').value).toBe('35')
    expect(input('nutrient_energy').disabled).toBe(true)
    // 目標紀錄區仍顯示原紀錄
    expect($('.target .main')!.textContent).toContain('牛肉麵')
    await click(saveButton())
    const set = putBody().payload.diet.amendments[0].set
    expect(set.food_id).toBe('f2')
    expect(set).toMatchObject({ quantity: '100', unit: 'ml' })
  })

  it('「+」選單：按 Esc 或點選單外面關閉', async () => {
    route()
    await open(ev('general', { finance: { expenses: [exp('100')] } }))
    await click($('button[aria-label="新增項目"]'))
    expect($('[role="menu"]')).not.toBeNull()
    $('[role="menu"]')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await flushPromises()
    expect($('[role="menu"]')).toBeNull()
    // Esc 只關選單，不關彈窗
    expect($('[role="dialog"]')).not.toBeNull()
    expect($('button[aria-label="新增項目"]')!.getAttribute('aria-expanded')).toBe('false')
    await click($('button[aria-label="新增項目"]'))
    expect($('[role="menu"]')).not.toBeNull()
    $('.sheet-body')!.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await flushPromises()
    expect($('[role="menu"]')).toBeNull()
    // 點選單裡的項目不算外面
    await click($('button[aria-label="新增項目"]'))
    $('[role="menuitem"]')!.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await flushPromises()
    expect($('[role="menu"]')).not.toBeNull()
  })

  it('沒有顯示在欄位下的錯誤鍵顯示在表單上方，有顯示的不重複', async () => {
    route({
      '/v1/events/e1': (m) => {
        if (m === 'PUT') throw new ApiError(422, 'invalid', '標籤不存在', 'finance.expenses[0].tag_ids[0]')
        return {}
      },
    })
    await open(ev('general', { finance: { expenses: [exp('100')] } }))
    await setInput('amount', '120')
    await click(saveButton())
    // 沒有標籤可選時標籤欄不顯示：錯誤放在表單上方
    expect($$('.sheet-body .err.top').map((e) => e.textContent)).toEqual(['標籤不存在'])
    apiMock.mockImplementation(async (m: string) => {
      if (m === 'PUT') throw new ApiError(422, 'invalid', '金額太大', 'finance.expenses[0].amount')
      return {}
    })
    await click(saveButton())
    expect(field('金額').querySelector('.err')!.textContent).toBe('金額太大')
    expect($$('.sheet-body .err.top')).toHaveLength(0)
  })

  it('設定變更：隱藏欄位的錯誤在上方，食品欄位的錯誤在欄位下', async () => {
    let field_ = 'ops[0].currency'
    route({
      '/v1/events/e1': (m) => {
        if (m === 'PUT') throw new ApiError(422, 'invalid', '內容不正確', field_)
        return {}
      },
    })
    const food = {
      kind: 'food', name: '豆漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: nut('40'),
      source: 'user', looked_up_at: null, units: [],
    }
    await open(ev('settings_change', { settings: { ops: [
      { op: 'category_create', ref: 'a', kind: 'budget', name: '旅遊', parent_id: 'bud1' },
      { op: 'food_create', ref: 'b', food },
    ] } }))
    // 有上層的預算沒有幣別欄：幣別錯誤顯示在表單上方
    await setInput('name', '出國')
    await click(saveButton())
    expect($$('.sheet-body .err.top').map((e) => e.textContent)).toEqual(['內容不正確'])
    // 食品的營養素錯誤（經設定變更欄位區轉給食品欄位區）顯示在該欄位下，不重複在上方
    field_ = 'ops[1].food.nutrients.fat'
    await click(saveButton())
    expect(currentTab()).toBe(1)
    expect($$('.sheet-body .err.top')).toHaveLength(0)
    expect($('.sheet-body .err')!.textContent).toBe('內容不正確')
  })

  it('設定變更：分類清單讀取失敗時頁尾顯示錯誤與重試，儲存停用；重試成功後恢復', async () => {
    let fail = true
    route({
      '/v1/events/e1': () => ({}),
      '/v1/categories?kind=tag': () => {
        if (fail) throw new ApiError(500, 'internal', '讀取失敗')
        return { items: [] }
      },
    })
    await open(ev('settings_change', { settings: { ops: [{ op: 'category_rename', id: 'cat1', name: '吃飯' }, { op: 'category_create', ref: 'a', kind: 'expense', name: '寵物' }] } }))
    await setInput('name', '外食')
    expect($('.sheet-foot .err.general')!.textContent).toContain('讀取失敗')
    expect(saveButton().disabled).toBe(true)
    fail = false
    await click(button('重試'))
    expect($('.sheet-foot .err.general')).toBeNull()
    expect(saveButton().disabled).toBe(false)
  })

  it('設定變更：不需要分類清單的操作不受讀取失敗影響', async () => {
    route({
      '/v1/events/e1': () => ({}),
      '/v1/categories?kind=tag': () => {
        throw new ApiError(500, 'internal', '讀取失敗')
      },
    })
    await open(ev('settings_change', { settings: { ops: [{ op: 'nutrient_target_set', nutrient: 'sodium', max: '2000' }] } }))
    await setInput('max', '1800')
    expect($('.sheet-foot .err.general')).toBeNull()
    expect(saveButton().disabled).toBe(false)
  })

  it('加支出、移除、再加收入：顯示收入的欄位區', async () => {
    route()
    await open(ev('general', { finance: { expenses: [exp('100')] } }))
    const addKind = async (label: string) => {
      await click($('button[aria-label="新增項目"]'))
      await click($$<HTMLButtonElement>('[role="menuitem"]').find((b) => b.textContent?.trim() === label))
    }
    await addKind('支出')
    expect(field('店家')).toBeDefined()
    await click(button('移除這一項'))
    await addKind('收入')
    expect(tabs()[currentTab()].getAttribute('aria-label')).toMatch(/^第 2 項 收入/)
    expect(field('入帳帳戶')).toBeDefined()
    expect(field('店家')).toBeUndefined()
  })

  it('背景中的表單在目錄晚到時送出的更新，不寫進目前項目，背景項目也不變成未儲存', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    route({
      '/v1/accounts': async () => {
        await gate
        return { items: [{ id: 'acc-usd', name: '美股帳戶', currency: 'USD', status: 'active', type: 'brokerage' }] }
      },
    })
    // 收入的帳戶是美元帳戶、幣別寫成 TWD：帳戶清單到了之後收入欄位區會依帳戶改幣別
    await open(ev('general', { finance: {
      expenses: [exp('100', { merchant: 'A' })],
      incomes: [{ amount: '10', currency: 'TWD', category_id: 'inc1', account_id: 'acc-usd', note: '' }],
    } }), 1)
    expect(field('入帳帳戶')).toBeDefined()
    await click(tabs()[0])
    expect(input('merchant').value).toBe('A')
    release()
    await flushPromises()
    expect(input('merchant').value).toBe('A')
    expect(input('amount').value).toBe('100')
    expect(tabs()[0].getAttribute('aria-label')).toBe('第 1 項 支出 A')
    expect(tabs()[0].querySelector('[data-testid="dot-dirty"]')).toBeNull()
    expect(tabs()[1].querySelector('[data-testid="dot-dirty"]')).toBeNull()
    expect(saveButton().disabled).toBe(true)
  })

  it('closes when draft content changed underneath', async () => {
    route()
    const w = await open(threeExpenses())
    await setInput('amount', '150')
    // 卡片重新讀取到相同內容：維持開啟
    await w.setProps({ event: threeExpenses() })
    await flushPromises()
    expect(isOpen(w)).toBe(true)
    // AI 取代了草稿（另一則訊息）：內容不同，關閉且不詢問、不送出
    await w.setProps({ event: ev('general', { finance: { expenses: [exp('999')] } }) })
    await flushPromises()
    expect(isOpen(w)).toBe(false)
    expect($('[role="alertdialog"]')).toBeNull()
    expect(puts()).toHaveLength(0)
  })

  describe('food search', () => {
    beforeEach(() => vi.useFakeTimers())
    afterEach(() => vi.useRealTimers())

    it('food search closes when switching item', async () => {
      route()
      let resolveSearch!: (v: unknown) => void
      searchMock.mockImplementation(() => new Promise((r) => (resolveSearch = r)))
      await open(mealEvent())
      await setInput('name', '@豆')
      await vi.advanceTimersByTimeAsync(300)
      await flushPromises()
      expect($('[role="listbox"], .pop')).not.toBeNull()
      await click(tabs()[1])
      expect($('.pop')).toBeNull()
      resolveSearch({ foods: [], hasMore: false })
      await flushPromises()
      expect($('.pop')).toBeNull()
      expect(input('name').value).toBe('豆漿')
      await click(tabs()[0])
      expect(input('name').value).toBe('@豆')
      expect($('.pop')).toBeNull()
    })
  })
})

describe('ItemSheet 帶入的項目', () => {
  const track = open

  it('income amendment：開啟不算修改，只改備註時 set 只有 note', async () => {
    route({ '/v1/events/e1': () => ({}) })
    // 目標的幣別欄與帳戶幣別不同（舊資料）：修改提案不依帳戶改幣別
    await track(ev('amendment', { finance: { amendments: [{
      target: 'income_line', target_id: 'i', action: 'update', set: {},
      current: { amount: '1000', currency: 'TWD', category_id: 'inc1', account_id: 'acc-usd', note: '', occurred_on: '2026-12-01' },
    }] } }))
    expect(tabs()[0].querySelector('[data-testid="dot-dirty"]')).toBeNull()
    expect(saveButton().disabled).toBe(true)
    await setInput('note', '獎金')
    await click(saveButton())
    expect(putBody().payload.finance.amendments[0].set).toEqual({ note: '獎金' })
  })

  it('帳戶清單晚到：收入草稿依帳戶正規化幣別，不出現未儲存', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    route({
      '/v1/accounts': async () => {
        await gate
        return { items: [{ id: 'acc-usd', name: '美股帳戶', currency: 'USD', status: 'active', type: 'brokerage' }] }
      },
    })
    await track(ev('salary', { finance: { incomes: [{ amount: '10', currency: 'TWD', category_id: 'inc1', account_id: 'acc-usd', note: '' }] } }))
    release()
    await flushPromises()
    expect($<HTMLInputElement>('.sheet-body input[name="currency"]')!.value).toBe('USD')
    expect(tabs()[0].querySelector('[data-testid="dot-dirty"]')).toBeNull()
    expect(saveButton().disabled).toBe(true)
  })

  describe('飲食紀錄未完成的輸入', () => {
    const comp = { name: '麵', food_id: null, quantity: '200', unit: 'g', nutrients: nut('300'), source: 'estimate' }
    const withComponents = () =>
      ev('meal', {
        diet: {
          entries: [meal('牛肉麵', '2026-12-08T12:30:00+08:00', { components: [comp] }), meal('豆漿', '2026-12-08T12:40:00+08:00')],
          new_foods: [],
        },
      })
    const qty = () => $<HTMLInputElement>('.sheet-body input[aria-label="麵 用量"]')!
    const mode = (label: string) => $$<HTMLButtonElement>('.sheet-body .mode button').find((b) => b.textContent === label)!

    it('草稿切到明細後儲存：送出明細，不帶營養、來源與引用', async () => {
      route({ '/v1/events/e1': () => ({}) })
      await open(mealEvent())
      await click(mode('明細'))
      await click(saveButton())
      const e = putBody().payload.diet.entries[0]
      expect(e.components).toHaveLength(1)
      expect(e.components[0]).toMatchObject({ name: '牛肉麵', food_id: null, quantity: '1', unit: '碗', source: 'user' })
      expect(e.nutrients).toBeUndefined()
      expect(e.source).toBeUndefined()
      expect(e.food_id).toBeNull()
      expect(e.food_ref).toBeNull()
    })

    it('拆解草稿切回營養素後儲存：送出合計營養與自訂來源，不帶明細', async () => {
      route({ '/v1/events/e1': () => ({}) })
      await open(withComponents())
      await click(mode('營養素'))
      await click(saveButton())
      const e = putBody().payload.diet.entries[0]
      expect(e.components).toBeUndefined()
      expect(e.nutrients.energy).toBe('300')
      expect(e.source).toBe('user')
    })

    it('明細列輸入中：切到別項再切回，輸入保留；未修正時儲存被擋下並切回該項顯示原因', async () => {
      route({ '/v1/events/e1': () => ({}) })
      await track(withComponents())
      qty().value = 'abc'
      qty().dispatchEvent(new Event('input'))
      await flushPromises()
      await click(tabs()[1])
      await setInput('note', 'x')
      await click(tabs()[0])
      expect(qty().value).toBe('abc')
      expect($('[data-testid="component-errors"]')).not.toBeNull()
      await click(tabs()[1])
      await click(saveButton())
      expect(puts()).toHaveLength(0)
      expect(currentTab()).toBe(0)
      expect(qty().value).toBe('abc')
      expect($('.sheet-body .err.top')!.textContent).toBe('明細尚未完成，請先修正')
      expect(tabs()[0].querySelector('[data-testid="dot-error"]')).not.toBeNull()
      qty().value = '250'
      qty().dispatchEvent(new Event('input'))
      qty().dispatchEvent(new Event('change'))
      await flushPromises()
      await click(saveButton())
      expect(puts()).toHaveLength(1)
      expect(putBody().payload.diet.entries[0].components[0].quantity).toBe('250')
    })

    it('只剩一項時移除不生效，也不清掉該項回報的未完成狀態', async () => {
      route({ '/v1/events/e1': () => ({}) })
      await track(ev('meal', { diet: { entries: [meal('牛肉麵', '2026-12-08T12:30:00+08:00', { components: [comp] })], new_foods: [] } }))
      await setInput('note', '加辣')
      qty().value = 'abc'
      qty().dispatchEvent(new Event('input'))
      await flushPromises()
      const remove = button('移除這一項')!
      expect(remove.disabled).toBe(true)
      // 按鈕失效時仍被觸發（例如停用狀態尚未更新）
      remove.disabled = false
      await click(remove)
      expect(tabs()).toHaveLength(1)
      await click(saveButton())
      expect(puts()).toHaveLength(0)
      expect($('.sheet-body .err.top')!.textContent).toBe('明細尚未完成，請先修正')
    })

    it('品名選了食品但還沒確認移除明細：儲存被擋下並顯示原因；確認後才送出引用', async () => {
      vi.useFakeTimers()
      onTestFinished(() => {
        vi.useRealTimers()
      })
      route({ '/v1/events/e1': () => ({}) })
      const food: Food = {
        id: 'f2', kind: 'food', owner: 'me', name: '無糖豆漿', aliases: '', category: '', description: '', brand: '',
        base_amount: '100', base_unit: 'ml', nutrients: nut('35', '3'), source: 'user', looked_up_at: null,
        status: 'active', units: [], ingredients: [],
      }
      searchMock.mockResolvedValue({ foods: [food], hasMore: false })
      await track(withComponents())
      await setInput('note', '加辣')
      await setInput('name', '@豆漿')
      await vi.advanceTimersByTimeAsync(300)
      await flushPromises()
      await click($('[role="option"]'))
      expect($('.sheet-body .confirm')!.textContent).toContain('改為引用食品會移除拆解明細')
      await click(saveButton())
      expect(puts()).toHaveLength(0)
      expect($('.sheet-body .err.top')!.textContent).toBe('請先確認是否改為引用食品')
      expect(tabs()[0].querySelector('[data-testid="dot-error"]')).not.toBeNull()
      await click($$<HTMLButtonElement>('.sheet-body .confirm button').find((b) => b.textContent?.trim() === '確定'))
      await click(saveButton())
      expect(puts()).toHaveLength(1)
      expect(putBody().payload.diet.entries[0].food_id).toBe('f2')
    })
  })

  it('投資交易：標的清單讀取失敗時不要求新標的欄位；下次開啟重讀', async () => {
    let fail = true
    route({
      '/v1/instruments': () => {
        if (fail) throw new Error('boom')
        return { items: [{ symbol: 'VT', market: 'US' }] }
      },
      '/v1/events/e1': () => ({}),
    })
    const event = ev('general', { finance: { trades: [{ account_id: 'acc-usd', symbol: 'NEWX', quantity: '1', price: '10', fee: '', tax: '', note: '' }] } })
    const w = await track(event)
    expect($('.sheet-body input[name="name"]')).toBeNull()
    await setInput('quantity', '2')
    await click(saveButton())
    expect(puts()).toHaveLength(1)
    // 重新開啟：重讀清單，讀到後未知代號要求名稱與類別
    fail = false
    await w.setProps({ modelValue: true })
    await flushPromises()
    expect(apiMock.mock.calls.filter((c) => c[1] === '/v1/instruments')).toHaveLength(2)
    expect($('.sheet-body input[name="name"]')).not.toBeNull()
  })

  it('移除仍被引用的新食品：後端錯誤顯示在引用它的紀錄', async () => {
    route({
      '/v1/events/e1': (m) => {
        if (m === 'PUT') throw new ApiError(422, 'invalid', 'food_ref 必須是 ref:<代稱>，且指向同一草稿的 new_foods', 'diet.entries[0].food_ref')
        return {}
      },
    })
    await track(ev('meal', { diet: {
      entries: [meal('牛肉麵', '2026-12-08T12:30:00+08:00', { food_ref: 'ref:n', food_name: '牛肉麵' })],
      new_foods: [{ ref: 'n', save: true, food: { name: '牛肉麵', brand: '', base_amount: '1', base_unit: '碗', nutrients: nut('650') } }],
    } }), 1)
    expect(tabs()[1].getAttribute('aria-label')).toMatch(/^第 2 項 新食品/)
    await click(button('移除這一項'))
    await click(saveButton())
    expect(currentTab()).toBe(0)
    expect(field('品名').querySelector('.err')!.textContent).toContain('food_ref')
  })

  it('新食品改名：引用它的紀錄一併改名', async () => {
    route({ '/v1/events/e1': () => ({}) })
    await track(ev('meal', { diet: {
      entries: [meal('牛肉麵', '2026-12-08T12:30:00+08:00', { food_ref: 'ref:n', food_name: '牛肉麵' })],
      new_foods: [{ ref: 'n', save: true, food: { name: '牛肉麵', brand: '', base_amount: '1', base_unit: '碗', nutrients: nut('650') } }],
    } }), 1)
    await setInput('name', '紅燒牛肉麵')
    expect(saveButton().textContent?.trim()).toBe('儲存 2 項變更')
    await click(saveButton())
    const diet = putBody().payload.diet
    expect(diet.new_foods[0].food.name).toBe('紅燒牛肉麵')
    expect(diet.entries[0]).toMatchObject({ name: '紅燒牛肉麵', food_ref: 'ref:n', food_name: '紅燒牛肉麵' })
  })

  it('記帳草稿改日期：只改日期也可儲存，送出新的 occurred_on；日期空白時錯誤在日期欄', async () => {
    route({ '/v1/events/e1': () => ({}) })
    await track(threeExpenses())
    await setInput('occurred_on', '')
    expect(saveButton().textContent?.trim()).toBe('儲存')
    await click(saveButton())
    expect(puts()).toHaveLength(0)
    expect($('.sheet-head .err')!.textContent).toBe('請選擇日期')
    await setInput('occurred_on', '2026-12-09')
    await click(saveButton())
    expect(putBody().occurred_on).toBe('2026-12-09')
  })
})
