import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import FinanceRecords from './FinanceRecords.vue'
import { resetCatalog } from '../lib/catalog'

const cat = (id: string, name: string, parent_id: string | null = null) => ({ id, kind: 'expense', name, parent_id, status: 'active', merged_into: null })
// 設定頁順序：交通在飲食前面
const cats = [cat('tran', '交通'), cat('food', '飲食'), cat('lunch', '午餐', 'food'), cat('dinner', '晚餐', 'food'), cat('book', '書籍')]
const row = (id: string, date: string, amount: string, category_name: string, parent_name: string, over: Record<string, unknown> = {}) => ({
  line_id: id, event_id: `e${id}`, date, amount, currency: 'TWD', category_id: id, category_name, parent_name,
  item: '', merchant: '', note: '', source_type: 'chat', tag_ids: [], budget_override_id: null, ...over,
})
let expenses: unknown[]

beforeEach(() => {
  resetCatalog()
  apiMock.mockReset()
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/v1/categories?kind=expense')) return { items: cats }
    if (path.startsWith('/v1/categories')) return { items: [] }
    if (path.startsWith('/v1/expenses')) return { items: expenses, next: '', totals: { count: expenses.length, by_currency: [] } }
    if (path.startsWith('/v1/incomes')) return { items: [row('i1', '2026-11-29', '100', '薪資', '')], next: '', totals: { count: 1, by_currency: [] } }
    return { items: [] }
  })
})

async function mountView(url = '/records') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/records', component: FinanceRecords }] })
  await router.push(url)
  await router.isReady()
  const w = mount(FinanceRecords, { global: { plugins: [router] } })
  await flushPromises()
  return w
}

describe('財務紀錄依消費類型分組', () => {
  it('支出在當日內依消費類型分組，依設定頁順序排列，類型列有筆數與小計，底部當日合計', async () => {
    expenses = [
      row('a', '2026-11-29', '120', '午餐', '飲食', { item: '便當', merchant: '好吃店' }),
      row('b', '2026-11-29', '50', '交通', ''),
      row('c', '2026-11-29', '310', '晚餐', '飲食', { item: '拉麵' }),
      row('d', '2026-11-28', '400', '書籍', ''),
      row('e', '2026-11-28', '30', '舊分類', '已刪除大類'),
    ]
    const w = await mountView()
    const days = w.findAll('.day')
    expect(days).toHaveLength(2)
    expect(days[0].get('[data-testid="day-head"]').text()).toContain('3 筆')

    const g1 = days[0].findAll('[data-testid="type-group"]')
    expect(g1.map((g) => g.text())).toEqual(['交通150', '飲食2430'])
    expect(days[0].get('[data-testid="day-total"]').text()).toBe('當日合計480')

    // 目錄找不到的大類排最後
    const g2 = days[1].findAll('[data-testid="type-group"]').map((g) => g.attributes('aria-label'))
    expect(g2).toEqual(['書籍', '已刪除大類'])
    w.unmount()
  })

  it('類型預設收合，點類型列展開明細、再點收合', async () => {
    expenses = [
      row('a', '2026-11-29', '120', '午餐', '飲食', { item: '便當', merchant: '好吃店' }),
      row('c', '2026-11-29', '310', '晚餐', '飲食', { item: '拉麵' }),
      row('b', '2026-11-29', '50', '交通', ''),
    ]
    const w = await mountView()
    expect(w.findAll('[data-testid="record"]')).toHaveLength(0)

    const food = w.findAll('[data-testid="type-group"]')[1]
    const btn = food.get('button')
    expect(btn.attributes('aria-expanded')).toBe('false')
    await btn.trigger('click')
    expect(btn.attributes('aria-expanded')).toBe('true')
    const recs = w.findAll('[data-testid="record"]')
    expect(recs.map((r) => r.find('.name').text())).toEqual(['便當', '拉麵'])
    // 類型已在類型列，副標只列子類與店家
    expect(recs[0].find('.sub').text()).toBe('午餐 · 好吃店')
    expect(recs[1].find('.sub').text()).toBe('晚餐')

    // 點整列也能切換
    await food.trigger('click')
    expect(w.findAll('[data-testid="record"]')).toHaveLength(0)
    w.unmount()
  })

  it('收入不分組，明細直接列出並有當日合計', async () => {
    expenses = []
    const w = await mountView('/records?k=income')
    expect(w.findAll('[data-testid="type-group"]')).toHaveLength(0)
    expect(w.findAll('[data-testid="record"]')).toHaveLength(1)
    expect(w.get('[data-testid="day-total"]').text()).toBe('當日合計100')
    w.unmount()
  })
})
