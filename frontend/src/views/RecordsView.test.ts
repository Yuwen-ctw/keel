import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import RecordsView from './RecordsView.vue'
import { resetCatalog } from '../lib/catalog'

const cats = [
  { id: 'food', kind: 'expense', name: '飲食', parent_id: null, status: 'active', merged_into: null },
  { id: 'lunch', kind: 'expense', name: '午餐', parent_id: 'food', status: 'active', merged_into: null },
  { id: 'dinner', kind: 'expense', name: '晚餐', parent_id: 'food', status: 'active', merged_into: null },
  { id: 'tran', kind: 'expense', name: '交通', parent_id: null, status: 'active', merged_into: null },
]

const row = (over: Record<string, unknown> = {}) => ({
  line_id: 'l1',
  event_id: 'e1',
  date: '2026-11-22',
  amount: '120',
  category_id: 'lunch',
  category_name: '午餐',
  parent_name: '飲食',
  item: '便當',
  merchant: '好吃店',
  note: '加辣',
  source_type: 'chat',
  currency: 'TWD',
  ...over,
})

let expenses: (path: string) => unknown
let incomes: (path: string) => unknown
const incomePaths = () => apiMock.mock.calls.map((c) => c[1] as string).filter((p) => p.startsWith('/v1/incomes'))
const incomeCats = [
  { id: 'salary', kind: 'income', name: '薪資', parent_id: null, status: 'active', merged_into: null },
  { id: 'div', kind: 'income', name: '股利', parent_id: null, status: 'active', merged_into: null },
]
const incomeRow = (over: Record<string, unknown> = {}) => ({
  line_id: 'i1', event_id: 'e9', date: '2026-11-05', amount: '72000', category_id: 'salary', category_name: '薪資',
  parent_name: '', account_name: '國泰銀行', basket_account_name: '', note: '十一月', source_type: 'import', currency: 'TWD', ...over,
})
const expensePaths = () => apiMock.mock.calls.map((c) => c[1] as string).filter((p) => p.startsWith('/v1/expenses'))
const lastExpense = () => expensePaths().at(-1)!

async function mountView(url = '/records') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/records', component: RecordsView }] })
  await router.push(url)
  await router.isReady()
  const w = mount(RecordsView, { global: { plugins: [router] }, attachTo: document.body })
  await flushPromises()
  return { w, router }
}

// 消費類型預設收合：展開所有尚未展開的類型
async function expandAll(w: VueWrapper) {
  for (const b of w.findAll('[data-testid="type-group"] button[aria-expanded="false"]')) await b.trigger('click')
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date('2026-11-22T04:00:00Z'))
  resetCatalog()
  apiMock.mockReset()
  expenses = () => ({ items: [], next: '', totals: { count: 0, by_currency: [] } })
  incomes = () => ({ items: [], next: '', totals: { count: 0, by_currency: [] } })
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/v1/categories?kind=income')) return { items: incomeCats }
    if (path.startsWith('/v1/categories')) return { items: cats }
    if (path.startsWith('/v1/expenses')) return expenses(path)
    if (path.startsWith('/v1/incomes')) return incomes(path)
    return {}
  })
})
afterEach(() => {
  vi.useRealTimers()
  document.body.innerHTML = ''
})

describe('RecordsView', () => {
  it('預設本月，帶正確的 from、to', async () => {
    await mountView()
    const p = new URLSearchParams(lastExpense().split('?')[1])
    expect(p.get('from')).toBe('2026-11-01')
    expect(p.get('to')).toBe('2026-11-22')
  })

  it('換分類時重新查詢並帶 category_ids；選大類等於選全部子類，取消子類後不殘留大類', async () => {
    const { w } = await mountView()
    const before = expensePaths().length
    await w.findAll('button.chip').find((b) => b.text().startsWith('分類'))!.trigger('click')
    const boxes = w.findAll('[data-testid="cat-panel"] input[type="checkbox"]')
    await boxes[0].setValue(true) // 飲食 → 飲食 + 午餐
    await flushPromises()
    expect(expensePaths().length).toBe(before + 1)
    const p = new URLSearchParams(lastExpense().split('?')[1])
    expect(p.get('category_ids')).toBe('food')

    await boxes[1].setValue(false) // 取消午餐
    await flushPromises()
    expect(new URLSearchParams(lastExpense().split('?')[1]).get('category_ids')).toBe('dinner')
    expect((boxes[0].element as HTMLInputElement).checked).toBe(false)

    await boxes[3].setValue(true) // 沒有子類的大類：送出自己的 id
    await flushPromises()
    expect(new URLSearchParams(lastExpense().split('?')[1]).get('category_ids')).toBe('dinner,tran')
  })

  it('選滿大類底下全部子類時改送大類 id；部分選取仍送子類 id', async () => {
    const { w } = await mountView()
    await w.findAll('button.chip').find((b) => b.text().startsWith('分類'))!.trigger('click')
    const boxes = w.findAll('[data-testid="cat-panel"] input[type="checkbox"]')
    await boxes[1].setValue(true) // 午餐
    await flushPromises()
    expect(new URLSearchParams(lastExpense().split('?')[1]).get('category_ids')).toBe('lunch')
    await boxes[2].setValue(true) // 晚餐 → 全選，收斂成大類
    await flushPromises()
    expect(new URLSearchParams(lastExpense().split('?')[1]).get('category_ids')).toBe('food')
    expect((boxes[0].element as HTMLInputElement).checked).toBe(true)
  })

  it('舊網址只帶大類 id：大類與底下子類都顯示為已勾選，取消子類後展開成其餘子類', async () => {
    const { w } = await mountView('/records?c=food')
    await w.findAll('button.chip').find((b) => b.text().startsWith('分類'))!.trigger('click')
    const boxes = w.findAll('[data-testid="cat-panel"] input[type="checkbox"]')
    expect([0, 1, 2].map((i) => (boxes[i].element as HTMLInputElement).checked)).toEqual([true, true, true])
    expect((boxes[3].element as HTMLInputElement).checked).toBe(false)
    await boxes[1].setValue(false)
    await flushPromises()
    expect(new URLSearchParams(lastExpense().split('?')[1]).get('category_ids')).toBe('dinner')
  })

  it('跨年份的日期分組標題帶年份，今年維持月/日', async () => {
    expenses = () => ({
      items: [row({ line_id: 'a' }), row({ line_id: 'b', date: '2025-12-30' })],
      next: '',
      totals: { count: 2, by_currency: [{ currency: 'TWD', amount: '240' }] },
    })
    const { w } = await mountView()
    const heads = w.findAll('[data-testid="day-head"]').map((h) => h.text())
    expect(heads[0]).toContain('11/22（日）')
    expect(heads[0]).not.toContain('2026')
    expect(heads[1]).toContain('2025/12/30（二）')
  })

  it('美元支出以 US$ 顯示，當日小計與總合計都依幣別分列，不跨幣別相加', async () => {
    expenses = () => ({
      items: [row({ line_id: 'a', amount: '12.5', currency: 'USD' }), row({ line_id: 'b', amount: '120', currency: 'TWD' })],
      next: '',
      totals: { count: 2, by_currency: [{ currency: 'TWD', amount: '120' }, { currency: 'USD', amount: '12.5' }] },
    })
    const { w } = await mountView()
    await expandAll(w)
    const nums = w.findAll('[data-testid="record"] .num').map((x) => x.text())
    expect(nums).toEqual(['US$12.50', '120'])
    expect(w.get('[data-testid="day-total"]').text()).toBe('當日合計120 + US$12.50')
    expect(w.get('[data-testid="summary"]').text()).toBe('共 2 筆 · 合計 120 + US$12.50')
  })

  it('總合計以後端的依幣別合計為準：已載入的頁面只有台幣時也會列出美元', async () => {
    expenses = () => ({
      items: [row()],
      next: 'CUR1',
      totals: { count: 2, by_currency: [{ currency: 'TWD', amount: '120' }, { currency: 'USD', amount: '30' }] },
    })
    const { w } = await mountView()
    expect(w.get('[data-testid="summary"]').text()).toBe('共 2 筆 · 合計 120 + US$30')
  })

  it('空結果提供「上月」「近三個月」捷徑', async () => {
    const { w } = await mountView()
    const box = w.get('[data-testid="empty-state"]')
    expect(box.text()).toContain('這段期間沒有消費紀錄')
    await box.findAll('button').find((b) => b.text() === '近三個月')!.trigger('click')
    await flushPromises()
    expect(new URLSearchParams(lastExpense().split('?')[1]).get('from')).toBe('2026-09-01')
    await w.get('[data-testid="empty-state"]').findAll('button').find((b) => b.text() === '上月')!.trigger('click')
    await flushPromises()
    expect(new URLSearchParams(lastExpense().split('?')[1]).get('from')).toBe('2026-10-01')
  })

  it('篩選後請求失敗時清空舊資料並顯示錯誤', async () => {
    expenses = () => ({ items: [row()], next: '', totals: { count: 1, by_currency: [{ currency: 'TWD', amount: '120' }] } })
    const { w } = await mountView()
    await expandAll(w)
    expect(w.findAll('[data-testid="record"]').length).toBe(1)
    expenses = () => {
      throw new Error('boom')
    }
    await w.findAll('button.chip').find((b) => b.text() === '上月')!.trigger('click')
    await flushPromises()
    expect(w.findAll('[data-testid="record"]').length).toBe(0)
    expect(w.text()).toContain('載入失敗')
  })

  it('日期分組與小計正確，並顯示摘要與星期', async () => {
    expenses = () => ({
      items: [
        row({ line_id: 'a', amount: '120.50' }),
        row({ line_id: 'b', amount: '80', item: '', merchant: '捷運', parent_name: '', category_name: '交通' }),
        row({ line_id: 'c', date: '2026-11-21', amount: '30', item: '', merchant: '' }),
      ],
      next: '',
      totals: { count: 3, by_currency: [{ currency: 'TWD', amount: '230.5' }] },
    })
    const { w } = await mountView()
    expect(w.get('[data-testid="summary"]').text()).toBe('共 3 筆 · 合計 231')
    const heads = w.findAll('[data-testid="day-head"]').map((h) => h.text())
    expect(heads[0]).toContain('11/22（日）')
    expect(heads[0]).toContain('2 筆')
    expect(heads[1]).toContain('11/21（六）')
    expect(heads[1]).toContain('1 筆')
    expect(w.findAll('[data-testid="day-total"]').map((t) => t.text())).toEqual(['當日合計201', '當日合計30'])
    await expandAll(w)
    const rows = w.findAll('[data-testid="record"]').map((r) => r.text())
    expect(rows[0]).toContain('便當')
    // 依消費類型分組後，大類在組標題，副標只列子類
    expect(rows[0]).toContain('午餐')
    expect(w.findAll('[data-testid="type-group"]').map((g) => g.attributes('aria-label'))).toContain('飲食')
    expect(rows[1]).toContain('捷運')
    expect(rows[2]).toContain('支出')
  })

  it('「載入更多」會帶 before', async () => {
    expenses = (path) =>
      path.includes('before=')
        ? { items: [row({ line_id: 'b', date: '2026-11-20' })], next: '', totals: { count: 2, by_currency: [{ currency: 'TWD', amount: '240' }] } }
        : { items: [row()], next: 'CUR1', totals: { count: 2, by_currency: [{ currency: 'TWD', amount: '240' }] } }
    const { w } = await mountView()
    await w.findAll('button').find((b) => b.text() === '載入更多')!.trigger('click')
    await flushPromises()
    expect(new URLSearchParams(lastExpense().split('?')[1]).get('before')).toBe('CUR1')
    await expandAll(w)
    expect(w.findAll('[data-testid="record"]').length).toBe(2)
    expect(w.findAll('button').some((b) => b.text() === '載入更多')).toBe(false)
  })

  it('點一列會打開修改表單', async () => {
    expenses = () => ({ items: [row()], next: '', totals: { count: 1, by_currency: [{ currency: 'TWD', amount: '120' }] } })
    const { w } = await mountView()
    await expandAll(w)
    await w.get('[data-testid="record"]').trigger('click')
    const dlg = document.body.querySelector('[role="dialog"]')!
    expect(dlg.textContent).toContain('2026-11-22')
    expect((dlg.querySelector('[name="merchant"]') as HTMLInputElement).value).toBe('好吃店')
    expect((dlg.querySelector('[name="note"]') as HTMLInputElement).value).toBe('加辣')
    expect(dlg.textContent).toContain('對話')
    w.unmount()
  })

  it('空結果顯示「這段期間沒有消費紀錄」', async () => {
    const { w } = await mountView()
    expect(w.text()).toContain('這段期間沒有消費紀錄')
  })

  it('搜尋 300ms 後才查詢，且篩選存進網址 query、重新載入後還原', async () => {
    const { w, router } = await mountView()
    const before = expensePaths().length
    await w.get('input[type="search"]').setValue('咖啡')
    vi.advanceTimersByTime(299)
    await flushPromises()
    expect(expensePaths().length).toBe(before)
    vi.advanceTimersByTime(1)
    await flushPromises()
    expect(new URLSearchParams(lastExpense().split('?')[1]).get('q')).toBe('咖啡')
    expect(router.currentRoute.value.query.q).toBe('咖啡')
    w.unmount()

    apiMock.mockClear()
    await mountView('/records?p=last&q=%E5%92%96%E5%95%A1&c=food,lunch')
    const p = new URLSearchParams(lastExpense().split('?')[1])
    expect(p.get('from')).toBe('2026-10-01')
    expect(p.get('to')).toBe('2026-10-31')
    expect(p.get('q')).toBe('咖啡')
    expect(p.get('category_ids')).toBe('food,lunch')
  })
})

describe('RecordsView 收入', () => {
  it('切換到收入：查 /v1/incomes 並帶期間，網址記下 k=income，搜尋提示改為備註', async () => {
    const { w, router } = await mountView()
    await w.get('[data-testid="kind-income"]').trigger('click')
    await flushPromises()
    const p = new URLSearchParams(incomePaths().at(-1)!.split('?')[1])
    expect(p.get('from')).toBe('2026-11-01')
    expect(p.get('to')).toBe('2026-11-22')
    expect(router.currentRoute.value.query.k).toBe('income')
    expect(w.get('input[type="search"]').attributes('placeholder')).toBe('搜尋備註')
    w.unmount()
  })

  it('收入列表顯示類型與帳戶，點開修改表單列出入帳帳戶與配息來源', async () => {
    incomes = () => ({
      items: [incomeRow(), incomeRow({ line_id: 'i2', date: '2026-11-04', amount: '3200', category_id: 'div', category_name: '股利', account_name: '', basket_account_name: '台股證券', note: '' })],
      next: '', totals: { count: 2, by_currency: [{ currency: 'TWD', amount: '75200' }] },
    })
    const { w } = await mountView('/records?k=income')
    expect(w.get('[data-testid="summary"]').text()).toContain('75,200')
    const recs = w.findAll('[data-testid="record"]')
    expect(recs[0].text()).toContain('薪資')
    expect(recs[0].text()).toContain('國泰銀行')
    expect(recs[1].text()).toContain('台股證券')
    await recs[1].trigger('click')
    const dlg = document.body.querySelector('[role="dialog"]')!
    expect(dlg.textContent).toContain('修改收入')
    expect(dlg.textContent).toContain('配息來源')
    expect(dlg.textContent).toContain('台股證券')
    expect(dlg.textContent).toContain('入帳帳戶')
    w.unmount()
  })

  it('收入的分類篩選列出收入類型；切換種類時清掉已選分類', async () => {
    const { w } = await mountView('/records?c=lunch')
    await w.get('[data-testid="kind-income"]').trigger('click')
    await flushPromises()
    expect(new URLSearchParams(incomePaths().at(-1)!.split('?')[1]).get('category_ids')).toBeNull()
    await w.get('[aria-expanded]').trigger('click')
    const panel = w.get('[data-testid="cat-panel"]').text()
    expect(panel).toContain('薪資')
    expect(panel).not.toContain('午餐')
    w.unmount()
  })

  it('moduleTab 為 diet 時顯示飲食紀錄而不呼叫財務紀錄 API', async () => {
    const { moduleTab } = await import('../lib/moduleTab')
    apiMock.mockReset()
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/diet/meals')) return { entries: [] }
      throw new Error('unexpected ' + path)
    })
    moduleTab.value = 'diet'
    try {
      const { w } = await mountView()
      expect(w.text()).toContain('飲食紀錄')
      const paths = apiMock.mock.calls.map((c) => c[1] as string)
      expect(paths.some((p) => p.startsWith('/v1/diet/meals'))).toBe(true)
      expect(paths.some((p) => p.startsWith('/v1/expenses') || p.startsWith('/v1/incomes'))).toBe(false)
      w.unmount()
    } finally {
      moduleTab.value = 'finance'
    }
  })

  it('收入空結果顯示「這段期間沒有收入紀錄」', async () => {
    const { w } = await mountView('/records?k=income')
    expect(w.text()).toContain('這段期間沒有收入紀錄')
    expect(expensePaths()).toHaveLength(0)
    w.unmount()
  })
})
