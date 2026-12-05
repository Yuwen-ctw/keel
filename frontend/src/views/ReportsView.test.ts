import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import ReportsView from './ReportsView.vue'
import { resetCatalog } from '../lib/catalog'
import { clearQueryCache } from '../lib/queryCache'

const pivot = {
  cells: [
    { row: ['餐飲'], col: ['2026-11'], value: '2000' },
    { row: ['餐飲'], col: ['2025'], value: '9000' },
  ],
  row_totals: { 餐飲: '2000' },
  col_totals: { '2026-11': '2000' },
  total: '2000',
  excluded: { draft_count: 0, draft_amount: '0' },
  row_meta: { 餐飲: { ids: ['c1'], has_children: false } },
}

type Body = { rows: string[]; cols: string[]; category_ids?: string[]; from: string; to: string }
function setup() {
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/v1/categories'))
      return { items: [{ id: 'c1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null }] }
    if (path === '/v1/reports/pivot') return pivot
    if (path.startsWith('/v1/expenses')) return { items: [], next: '', totals: { count: 0, by_currency: [] } }
    throw new Error('unexpected ' + path)
  })
}
const pivotBodies = () => apiMock.mock.calls.filter((c) => c[1] === '/v1/reports/pivot').map((c) => c[2] as Body)
const btn = (w: ReturnType<typeof mount>, label: string) => w.findAll('button').find((b) => b.text() === label)!

describe('ReportsView', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-11-27T04:00:00Z'))
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('預設為月：顯示年度切換，今年不能往後', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    expect(btn(w, '月').attributes('aria-pressed')).toBe('true')
    expect(w.get('[data-testid="period"]').text()).toBe('2026')
    expect(w.get('[aria-label="下一年"]').attributes('disabled')).toBeDefined()
    await w.get('[aria-label="上一年"]').trigger('click')
    await flushPromises()
    expect(w.get('[data-testid="period"]').text()).toBe('2025')
    expect(pivotBodies().at(-1)).toMatchObject({ from: '2025-01-01', to: '2025-12-31', cols: ['month'] })
    expect(w.get('[aria-label="下一年"]').attributes('disabled')).toBeUndefined()
  })

  it('年：顯示全部年度，沒有期間切換', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await btn(w, '年').trigger('click')
    await flushPromises()
    expect(w.get('[data-testid="period"]').text()).toBe('全部年度')
    expect(w.find('[aria-label="上一年"]').exists()).toBe(false)
    expect(pivotBodies().at(-1)).toMatchObject({ cols: ['year'] })
  })

  it('日：顯示月份切換，本月不能往後', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await btn(w, '日').trigger('click')
    await flushPromises()
    expect(w.get('[data-testid="period"]').text()).toBe('2026/11')
    expect(w.get('[aria-label="下一個月"]').attributes('disabled')).toBeDefined()
    await w.get('[aria-label="上一個月"]').trigger('click')
    expect(w.get('[data-testid="period"]').text()).toBe('2026/10')
  })

  it('沒有分頁切換與操作說明', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    expect(w.find('[aria-label="報表種類"]').exists()).toBe(false)
    for (const s of ['指標', '滑動', '點選', '點擊']) expect(w.text()).not.toContain(s)
  })
})

describe('ReportsView 面板', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-11-27T04:00:00Z'))
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
    document.body.innerHTML = ''
  })
  afterEach(() => {
    vi.useRealTimers()
  })
  const mountView = () => mount(ReportsView, { global: { stubs: { teleport: true } } })

  it('月表格的格子開面板，日曆 › 切到該月的日檢視', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    await w.get('[data-cell="餐飲|2026-11"]').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('餐飲 · 2026/11')
    await btn(w, '日曆 ›').trigger('click')
    await flushPromises()
    expect(btn(w, '日').attributes('aria-pressed')).toBe('true')
    expect(w.get('[data-testid="period"]').text()).toBe('2026/11')
    expect(w.text()).not.toContain('日曆 ›')
    expect((w.get('select').element as HTMLSelectElement).value).toBe('c1')
    expect(pivotBodies().at(-1)).toMatchObject({ cols: ['day'], category_ids: ['c1'], from: '2026-11-01' })
  })

  it('年表格的格子開面板，2025 各月 › 切到該年的月表格', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    await btn(w, '年').trigger('click')
    await flushPromises()
    await w.get('[data-cell="餐飲|2025"]').trigger('click')
    await flushPromises()
    await btn(w, '2025 各月 ›').trigger('click')
    await flushPromises()
    expect(btn(w, '月').attributes('aria-pressed')).toBe('true')
    expect(w.get('[data-testid="period"]').text()).toBe('2025')
  })
})

describe('ReportsView 快取', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-11-27T04:00:00Z'))
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
    document.body.innerHTML = ''
  })
  afterEach(() => {
    vi.useRealTimers()
  })
  const mountView = () => mount(ReportsView, { global: { stubs: { teleport: true } } })

  it('月 → 日 → 月：元件重建後立即顯示，同一造訪內不再發 pivot 請求', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    await btn(w, '日').trigger('click')
    await flushPromises()
    expect(pivotBodies()).toHaveLength(2)
    await btn(w, '月').trigger('click')
    expect(w.find('[data-cell="餐飲|2026-11"]').exists()).toBe(true)
    expect(w.text()).not.toContain('載入中')
    await flushPromises()
    expect(pivotBodies()).toHaveLength(2)
  })

  it('重新掛載報表頁：查過的組合立即顯示，並背景更新一次', async () => {
    setup()
    mountView().unmount()
    await flushPromises()
    const w = mountView()
    expect(w.find('[data-cell="餐飲|2026-11"]').exists()).toBe(true)
    await flushPromises()
    expect(pivotBodies()).toHaveLength(2)
  })

  it('快取清空後：回到查過的組合走載入流程並重新請求', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    await w.get('[aria-label="上一年"]').trigger('click')
    await flushPromises()
    clearQueryCache()
    await w.get('[aria-label="下一年"]').trigger('click')
    expect(w.get('.scroll').classes()).toContain('dim')
    await flushPromises()
    expect(pivotBodies()).toHaveLength(3)
  })

  it('面板長條與日曆查同一組合時共用快取：前往日曆不再請求', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    await w.get('[data-cell="餐飲|2026-11"]').trigger('click')
    await flushPromises()
    await btn(w, '日曆 ›').trigger('click')
    await flushPromises()
    const dayC1 = pivotBodies().filter((b) => b.cols[0] === 'day' && b.category_ids?.[0] === 'c1')
    expect(dayC1).toHaveLength(1)
  })
})
