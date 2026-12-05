import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import PivotTable from './PivotTable.vue'
import { resetCatalog } from '../../lib/catalog'
import { clearQueryCache } from '../../lib/queryCache'
import type { PanelTarget, PivotBody } from './types'

const TODAY = '2026-11-27'
const monthPivot = {
  cells: [
    { row: ['餐飲'], col: ['2026-10'], value: '3000' },
    { row: ['餐飲'], col: ['2026-11'], value: '2000' },
    { row: ['交通'], col: ['2026-11'], value: '500' },
  ],
  row_totals: { 餐飲: '5000', 交通: '500' },
  col_totals: { '2026-10': '3000', '2026-11': '2500' },
  total: '5500',
  excluded: { draft_count: 1, draft_amount: '100' },
  row_meta: { 餐飲: { ids: ['c1'], has_children: true }, 交通: { ids: ['c2'], has_children: true } },
}
const subPivot = {
  cells: [
    { row: ['外食'], col: ['2026-11'], value: '1200' },
    { row: ['(未細分)'], col: ['2026-11'], value: '800' },
  ],
  row_totals: { 外食: '1200', '(未細分)': '800' },
  row_meta: { 外食: { ids: ['c1a'], has_children: false }, '(未細分)': { ids: ['c1'], has_children: false } },
  col_totals: { '2026-11': '2000' },
  total: '2000',
  excluded: { draft_count: 0, draft_amount: '0' },
}
const yearPivot = {
  cells: [
    { row: ['餐飲'], col: ['2025'], value: '9000' },
    { row: ['餐飲'], col: ['2026'], value: '5000' },
  ],
  row_totals: { 餐飲: '14000' },
  row_meta: { 餐飲: { ids: ['c1'], has_children: true } },
  col_totals: { '2025': '9000', '2026': '5000' },
  total: '14000',
  excluded: { draft_count: 0, draft_amount: '0' },
}

function setup(o: { pivotFn?: (body: PivotBody) => unknown } = {}) {
  apiMock.mockImplementation(async (_m: string, path: string, body?: PivotBody) => {
    if (path.startsWith('/v1/categories'))
      return {
        items: [
          { id: 'c1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null },
          { id: 'c2', kind: 'expense', name: '交通', parent_id: null, status: 'active', merged_into: null },
          { id: 'c1a', kind: 'expense', name: '外食', parent_id: 'c1', status: 'active', merged_into: null },
          { id: 'c2a', kind: 'expense', name: '捷運', parent_id: 'c2', status: 'active', merged_into: null },
        ],
      }
    if (path === '/v1/reports/pivot') {
      if (o.pivotFn) return o.pivotFn(body!)
      if (body!.rows[0] === 'subcategory') return subPivot
      return body!.cols[0] === 'year' ? yearPivot : monthPivot
    }
    throw new Error('unexpected ' + path)
  })
}
const pivotBodies = () => apiMock.mock.calls.filter((c) => c[1] === '/v1/reports/pivot').map((c) => c[2] as PivotBody)
const headers = (w: ReturnType<typeof mount>) => w.findAll('thead th').map((t) => t.text())
const opened = (w: ReturnType<typeof mount>) => (w.emitted('open') ?? []).map((e) => e[0] as PanelTarget)

describe('PivotTable', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
  })

  it('月：今年只列到本月，最新在左，分類在前、合計在最後', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    const h = headers(w)
    expect(h.slice(0, 3)).toEqual(['分類', '2026/11', '2026/10'])
    expect(h).toHaveLength(13)
    expect(h[11]).toBe('2026/01')
    expect(h[12]).toBe('合計')
    expect(pivotBodies()[0]).toMatchObject({ rows: ['category'], cols: ['month'], from: '2026-01-01', to: TODAY })
    expect(w.text()).toContain('已排除 1 筆草稿')
  })

  it('月：過去年度固定 12 個月，期間為整年', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2025, today: TODAY } })
    await flushPromises()
    const h = headers(w)
    expect(h).toHaveLength(14)
    expect(h[1]).toBe('2025/12')
    expect(h[13]).toBe('合計')
    expect(pivotBodies()[0]).toMatchObject({ from: '2025-01-01', to: '2025-12-31' })
  })

  it('點大類儲存格開啟面板', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.get('[data-cell="餐飲|2026-11"]').trigger('click')
    expect(opened(w)[0]).toEqual({
      title: '餐飲 · 2026/11',
      amount: '2000',
      from: '2026-11-01',
      to: TODAY,
      categoryIds: ['c1'],
      direct: false,
      bars: 'day',
      view: { mode: 'day', month: '2026-11', category: 'c1' },
    })
  })

  it('展開小類：一般小類用小類 ID，(未細分) 用大類 ID 並標 direct', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.findAll('button').find((b) => b.text().includes('餐飲'))!.trigger('click')
    await flushPromises()
    const sub = pivotBodies().filter((b) => b.rows[0] === 'subcategory')
    expect(sub).toHaveLength(1)
    expect(sub[0].category_ids).toEqual(['c1'])
    await w.get('[data-cell="餐飲/外食|2026-11"]').trigger('click')
    await w.get('[data-cell="餐飲/(未細分)|2026-11"]').trigger('click')
    const [a, b] = opened(w)
    expect(a).toMatchObject({ title: '外食 · 2026/11', amount: '1200', categoryIds: ['c1a'], direct: false, view: { mode: 'day', month: '2026-11', category: 'c1a' } })
    expect(b).toMatchObject({ title: '餐飲 (未細分) · 2026/11', amount: '800', categoryIds: ['c1'], direct: true, view: { mode: 'day', month: '2026-11', category: 'c1' } })
  })

  it('合計列、合計欄與空白格不是按鈕', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    expect(w.findAll('tfoot button')).toHaveLength(0)
    expect(w.findAll('td.tot button')).toHaveLength(0)
    expect(w.find('[data-cell="交通|2026-10"]').exists()).toBe(false)
  })

  it('年：全部年度、新到舊，面板為每月長條並可檢視該年', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'year', year: 2026, today: TODAY } })
    await flushPromises()
    expect(pivotBodies()[0]).toMatchObject({ cols: ['year'], from: '1900-01-01', to: TODAY })
    expect(headers(w)).toEqual(['分類', '2026', '2025', '合計'])
    await w.get('[data-cell="餐飲|2025"]').trigger('click')
    expect(opened(w)[0]).toMatchObject({
      title: '餐飲 · 2025', amount: '9000', from: '2025-01-01', to: '2025-12-31', bars: 'month', view: { mode: 'month', year: 2025 },
    })
  })

  it('舊的回應晚到時被丟棄', async () => {
    let resolveOld: (v: unknown) => void = () => {}
    let n = 0
    setup({
      pivotFn: () => {
        n++
        if (n === 1) return new Promise((r) => (resolveOld = r))
        return yearPivot
      },
    })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.setProps({ mode: 'year' })
    await flushPromises()
    resolveOld(monthPivot)
    await flushPromises()
    expect(headers(w)).toEqual(['分類', '2026', '2025', '合計'])
  })

  it('失敗顯示錯誤，重試後成功', async () => {
    let fail = true
    setup({
      pivotFn: () => {
        if (fail) throw new Error('x')
        return monthPivot
      },
    })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    expect(w.get('[role="alert"]').text()).toContain('載入失敗')
    fail = false
    await w.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('5,500')
  })

  it('缺匯率時顯示提示', async () => {
    setup({ pivotFn: () => ({ ...monthPivot, incomplete: true, missing: ['USDTWD'] }) })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    expect(w.get('.warn').text()).toContain('部分外幣明細缺匯率，未計入')
  })
})

describe('PivotTable 審查修正', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
  })

  it('本月與今年的儲存格：面板期間截到今天', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.get('[data-cell="餐飲|2026-11"]').trigger('click')
    await w.get('[data-cell="餐飲|2026-10"]').trigger('click')
    const [cur, past] = opened(w)
    expect(cur).toMatchObject({ from: '2026-11-01', to: TODAY })
    expect(past).toMatchObject({ from: '2026-10-01', to: '2026-10-31' })
    await w.setProps({ mode: 'year' })
    await flushPromises()
    await w.get('[data-cell="餐飲|2026"]').trigger('click')
    expect(opened(w)[2]).toMatchObject({ from: '2026-01-01', to: TODAY })
  })
})

describe('PivotTable 合計欄與多個展開', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
  })

  const metroPivot = {
    cells: [{ row: ['捷運'], col: ['2026-11'], value: '300' }],
    row_totals: { 捷運: '300' },
    row_meta: { 捷運: { ids: ['c2a'], has_children: false } },
    col_totals: { '2026-11': '300' },
    total: '300',
    excluded: { draft_count: 0, draft_amount: '0' },
  }
  function setupSubs() {
    setup({
      pivotFn: (b) => {
        if (b.rows[0] !== 'subcategory') return monthPivot
        return b.category_ids?.[0] === 'c2' ? metroPivot : subPivot
      },
    })
  }
  async function expand(w: ReturnType<typeof mount>, name: string) {
    await w.findAll('button').find((b) => b.text().includes(name))!.trigger('click')
    await flushPromises()
  }

  it('合計欄不凍結，只凍結分類欄', async () => {
    setupSubs()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await expand(w, '餐飲')
    expect(w.findAll('.c2')).toHaveLength(0)
    const ths = w.findAll('thead th')
    expect(ths[ths.length - 1].classes()).not.toContain('c1')
    for (const tr of w.findAll('tbody tr, tfoot tr')) {
      const tds = tr.findAll('td')
      expect(tds[tds.length - 1].classes()).toContain('tot')
    }
    expect(w.findAll('tbody tr.sub')).toHaveLength(2)
  })

  it('兩個大類同時展開，各自的子類格子正確', async () => {
    setupSubs()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await expand(w, '餐飲')
    await expand(w, '交通')
    expect(w.find('[data-cell="餐飲/捷運|2026-11"]').exists()).toBe(false)
    expect(w.find('[data-cell="交通/外食|2026-11"]').exists()).toBe(false)
    await w.get('[data-cell="餐飲/外食|2026-11"]').trigger('click')
    await w.get('[data-cell="交通/捷運|2026-11"]').trigger('click')
    const [a, b] = opened(w)
    expect(a).toMatchObject({ title: '外食 · 2026/11', amount: '1200', categoryIds: ['c1a'] })
    expect(b).toMatchObject({ title: '捷運 · 2026/11', amount: '300', categoryIds: ['c2a'] })
  })
})

describe('PivotTable 依 row_meta 決定展開與點擊', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
  })

  const withSolo = {
    ...monthPivot,
    row_meta: { 餐飲: { ids: ['c1'], has_children: true }, 交通: { ids: ['c2'], has_children: false } },
  }
  const rowTh = (w: ReturnType<typeof mount>, name: string) => w.findAll('tbody tr > th').find((t) => t.text() === name)!

  it('沒有子分類的大類不顯示展開按鈕，但保留對齊空白且儲存格可點', async () => {
    setup({ pivotFn: (b) => (b.rows[0] === 'subcategory' ? subPivot : withSolo) })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    expect(rowTh(w, '交通').find('button[aria-expanded]').exists()).toBe(false)
    expect(rowTh(w, '交通').find('.caret-space').exists()).toBe(true)
    expect(rowTh(w, '餐飲').find('button[aria-expanded]').exists()).toBe(true)
    await w.get('[data-cell="交通|2026-11"]').trigger('click')
    expect(opened(w)[0]).toMatchObject({ title: '交通 · 2026/11', categoryIds: ['c2'], direct: false })
  })

  it('分類快取沒有該大類時仍依 row_meta 運作', async () => {
    apiMock.mockImplementation(async (_m: string, path: string, body?: PivotBody) => {
      if (path.startsWith('/v1/categories')) return { items: [] }
      if (path === '/v1/reports/pivot') return body!.rows[0] === 'subcategory' ? subPivot : monthPivot
      throw new Error('unexpected ' + path)
    })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await rowTh(w, '餐飲').get('button[aria-expanded]').trigger('click')
    await flushPromises()
    await w.get('[data-cell="餐飲/外食|2026-11"]').trigger('click')
    expect(opened(w)[0]).toMatchObject({ categoryIds: ['c1a'] })
  })

  it('沒有 row_meta 的列當成沒有子分類且不可點', async () => {
    const { row_meta: _omit, ...bare } = monthPivot
    setup({ pivotFn: () => bare })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    expect(w.findAll('button[aria-expanded]')).toHaveLength(0)
    expect(w.findAll('.cell')).toHaveLength(0)
  })

  it('子查詢的未指定列以大類 ID 開啟並帶 direct', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await rowTh(w, '餐飲').get('button[aria-expanded]').trigger('click')
    await flushPromises()
    await w.get('[data-cell="餐飲/(未細分)|2026-11"]').trigger('click')
    expect(opened(w)[0]).toMatchObject({ categoryIds: ['c1'], direct: true })
  })
})

describe('PivotTable 同名多個分類與缺少 row_meta 的子列', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
  })

  it('一列對應多個分類時，展開與開啟明細都帶全部 ID', async () => {
    const merged = { ...monthPivot, row_meta: { 餐飲: { ids: ['c1', 'c9'], has_children: true }, 交通: { ids: ['c2'], has_children: true } } }
    const subMerged = { ...subPivot, row_meta: { 外食: { ids: ['c1a', 'c9a'], has_children: false }, '(未細分)': { ids: ['c1', 'c9'], has_children: false } } }
    setup({ pivotFn: (b) => (b.rows[0] === 'subcategory' ? subMerged : merged) })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.get('[data-cell="餐飲|2026-11"]').trigger('click')
    await w.findAll('button').find((b) => b.text().includes('餐飲'))!.trigger('click')
    await flushPromises()
    expect(pivotBodies().find((b) => b.rows[0] === 'subcategory')!.category_ids).toEqual(['c1', 'c9'])
    await w.get('[data-cell="餐飲/外食|2026-11"]').trigger('click')
    await w.get('[data-cell="餐飲/(未細分)|2026-11"]').trigger('click')
    const [top, sub, direct] = opened(w)
    expect(top).toMatchObject({ categoryIds: ['c1', 'c9'], view: { category: 'c1' } })
    expect(sub).toMatchObject({ categoryIds: ['c1a', 'c9a'], direct: false })
    expect(direct).toMatchObject({ categoryIds: ['c1', 'c9'], direct: true })
  })

  it('子列沒有 row_meta 時儲存格不是按鈕', async () => {
    const { row_meta: _omit, ...bareSub } = subPivot
    setup({ pivotFn: (b) => (b.rows[0] === 'subcategory' ? bareSub : monthPivot) })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.findAll('button').find((b) => b.text().includes('餐飲'))!.trigger('click')
    await flushPromises()
    expect(w.find('[data-cell="餐飲/外食|2026-11"]').exists()).toBe(false)
  })
})

describe('PivotTable 快取', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
  })

  const cell = (w: ReturnType<typeof mount>, k: string) => w.find(`[data-cell="${k}"]`)
  const withFood = (v: string) => ({
    ...monthPivot,
    cells: monthPivot.cells.map((c) => (c.row[0] === '餐飲' && c.col[0] === '2026-11' ? { ...c, value: v } : c)),
  })

  it('切回查過的年份：立即顯示、不淡化，同一造訪不再發請求', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.setProps({ year: 2025 })
    await flushPromises()
    expect(pivotBodies()).toHaveLength(2)
    await w.setProps({ year: 2026 })
    expect(headers(w)[1]).toBe('2026/11')
    expect(cell(w, '餐飲|2026-11').text()).toContain('2,000')
    expect(w.find('.scroll').classes()).not.toContain('dim')
    expect(w.text()).not.toContain('載入中')
    await flushPromises()
    expect(pivotBodies()).toHaveLength(2)
  })

  it('離開後重新掛載：快取立即顯示，背景更新一次並替換為新資料', async () => {
    setup()
    const w1 = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    w1.unmount()
    setup({ pivotFn: () => withFood('2500') })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    expect(cell(w, '餐飲|2026-11').text()).toContain('2,000')
    await flushPromises()
    expect(cell(w, '餐飲|2026-11').text()).toContain('2,500')
    expect(pivotBodies()).toHaveLength(2)
  })

  it('背景更新失敗：保留快取資料，不顯示「載入失敗」', async () => {
    setup()
    mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } }).unmount()
    await flushPromises()
    setup({
      pivotFn: () => {
        throw new Error('boom')
      },
    })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    expect(cell(w, '餐飲|2026-11').text()).toContain('2,000')
    expect(w.text()).not.toContain('載入失敗')
  })

  it('載入中切到已快取的年份：立即顯示快取，晚到的舊請求不覆蓋', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    let resolve!: (v: unknown) => void
    setup({ pivotFn: () => new Promise((r) => (resolve = r)) })
    await w.setProps({ year: 2025 })
    await w.setProps({ year: 2026 })
    resolve({ ...yearPivot, cells: [{ row: ['餐飲'], col: ['2025-03'], value: '7' }] })
    await flushPromises()
    expect(headers(w)[1]).toBe('2026/11')
    expect(cell(w, '餐飲|2026-11').text()).toContain('2,000')
  })

  it('子分類展開結果快取：換年再換回來後保持展開，不再發請求、直接顯示', async () => {
    setup()
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.findAll('button').find((b) => b.text().includes('餐飲'))!.trigger('click')
    await flushPromises()
    await w.setProps({ year: 2025 })
    await flushPromises()
    await w.setProps({ year: 2026 })
    const before = pivotBodies().length
    expect(w.find('[data-cell="餐飲/外食|2026-11"]').exists()).toBe(true)
    await flushPromises()
    expect(pivotBodies()).toHaveLength(before)
  })
})

describe('PivotTable 快取審查修正', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
  })
  const food = (w: ReturnType<typeof mount>) => w.get('[data-cell="餐飲|2026-11"]').text()

  it('快速切走再切回：先前發出的背景更新回來仍替換畫面', async () => {
    setup()
    mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } }).unmount()
    await flushPromises()
    const pending: Record<string, (v: unknown) => void> = {}
    setup({ pivotFn: (b) => new Promise((r) => (pending[b.from] = r)) })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await w.setProps({ year: 2025 })
    await w.setProps({ year: 2026 })
    expect(food(w)).toContain('2,000')
    pending['2026-01-01']({
      ...monthPivot,
      cells: monthPivot.cells.map((c) => (c.row[0] === '餐飲' && c.col[0] === '2026-11' ? { ...c, value: '2500' } : c)),
    })
    await flushPromises()
    expect(food(w)).toContain('2,500')
  })

  it('子分類：換年再換回來保持展開，先前發出的背景更新回來仍替換', async () => {
    setup()
    const w1 = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w1.findAll('button').find((b) => b.text().includes('餐飲'))!.trigger('click')
    await flushPromises()
    w1.unmount()
    let resolveSub: ((v: unknown) => void) | undefined
    setup({
      pivotFn: (b) =>
        b.rows[0] === 'subcategory' ? new Promise((r) => (resolveSub ??= r)) : b.from.startsWith('2026') ? monthPivot : yearPivot,
    })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    const expand = () => w.findAll('button').find((b) => b.text().includes('餐飲'))!.trigger('click')
    await expand()
    await w.setProps({ year: 2025 })
    await flushPromises()
    await w.setProps({ year: 2026 })
    await flushPromises()
    resolveSub!({ ...subPivot, cells: subPivot.cells.map((c) => (c.row[0] === '外食' ? { ...c, value: '1300' } : c)) })
    await flushPromises()
    expect(w.get('[data-cell="餐飲/外食|2026-11"]').text()).toContain('1,300')
  })
it('切到新年份載入失敗後，舊年份的背景更新回來不覆蓋錯誤畫面', async () => {
    setup()
    mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } }).unmount()
    await flushPromises()
    let resolve26!: (v: unknown) => void
    setup({
      pivotFn: (b) => {
        if (b.from.startsWith('2025')) throw new Error('boom')
        return new Promise((r) => (resolve26 = r))
      },
    })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await w.setProps({ year: 2025 })
    await flushPromises()
    expect(w.text()).toContain('載入失敗')
    resolve26(monthPivot)
    await flushPromises()
    expect(w.text()).toContain('載入失敗')
    expect(w.find('table').exists()).toBe(false)
  })
})

describe('PivotTable 換年時已展開的子分類', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearQueryCache()
  })
  const sub25 = { ...subPivot, cells: subPivot.cells.map((c) => (c.row[0] === '外食' ? { ...c, col: ['2025-11'], value: '777' } : c)) }
  const pivot25 = { ...monthPivot, cells: monthPivot.cells.map((c) => ({ ...c, col: [c.col[0].replace('2026', '2025')] })) }
  const subCalls = () => pivotBodies().filter((b) => b.rows[0] === 'subcategory')
  const foodBtn = (w: ReturnType<typeof mount>) => w.findAll('button').find((b) => b.text().includes('餐飲'))!
  type Pending = Record<string, (v: unknown) => void>

  it('換年載入中點開大類，新年份回來後子分類換成新年份並保持展開', async () => {
    const pending: Pending = {}
    setup({
      pivotFn: (b) => {
        if (b.rows[0] === 'subcategory') return b.from.startsWith('2025') ? sub25 : subPivot
        if (b.from.startsWith('2025')) return new Promise((r) => (pending.main25 = r))
        return monthPivot
      },
    })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.setProps({ year: 2025 })
    await foodBtn(w).trigger('click')
    await flushPromises()
    expect(subCalls().map((b) => b.from)).toEqual(['2026-01-01'])
    pending.main25(pivot25)
    await flushPromises()
    expect(subCalls().map((b) => b.from)).toEqual(['2026-01-01', '2025-01-01'])
    expect(foodBtn(w).attributes('aria-expanded')).toBe('true')
    expect(w.get('[data-cell="餐飲/外食|2025-11"]').text()).toContain('777')
  })

  it('新年份沒有這個大類時收合', async () => {
    const pending: Pending = {}
    const noFood = { ...pivot25, cells: pivot25.cells.filter((c) => c.row[0] !== '餐飲'), row_meta: { 交通: monthPivot.row_meta['交通'] } }
    setup({
      pivotFn: (b) => {
        if (b.rows[0] === 'subcategory') return subPivot
        if (b.from.startsWith('2025')) return new Promise((r) => (pending.main25 = r))
        return monthPivot
      },
    })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.setProps({ year: 2025 })
    await foodBtn(w).trigger('click')
    await flushPromises()
    pending.main25(noFood)
    await flushPromises()
    expect(w.findAll('tbody tr.sub')).toHaveLength(0)
    expect(w.findAll('button[aria-expanded="true"]')).toHaveLength(0)
    expect(subCalls()).toHaveLength(1)
  })

  it('舊年份的子分類請求晚回來時不覆蓋新年份', async () => {
    const pending: Pending = {}
    setup({
      pivotFn: (b) => {
        if (b.rows[0] === 'subcategory') return new Promise((r) => (pending[b.from] = r))
        if (b.from.startsWith('2025')) return new Promise((r) => (pending.main25 = r))
        return monthPivot
      },
    })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await flushPromises()
    await w.setProps({ year: 2025 })
    await foodBtn(w).trigger('click')
    await flushPromises()
    pending.main25(pivot25)
    await flushPromises()
    pending['2025-01-01'](sub25)
    await flushPromises()
    pending['2026-01-01'](subPivot)
    await flushPromises()
    expect(w.get('[data-cell="餐飲/外食|2025-11"]').text()).toContain('777')
    expect(w.find('[data-cell="餐飲/外食|2026-11"]').exists()).toBe(false)
  })

  it('同一年份的背景更新不重查子分類', async () => {
    setup()
    mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } }).unmount()
    await flushPromises()
    let resolveMain!: (v: unknown) => void
    setup({
      pivotFn: (b) => {
        if (b.rows[0] === 'subcategory') throw new Error('boom')
        return new Promise((r) => (resolveMain = r))
      },
    })
    const w = mount(PivotTable, { props: { mode: 'month', year: 2026, today: TODAY } })
    await foodBtn(w).trigger('click')
    await flushPromises()
    expect(subCalls()).toHaveLength(1)
    expect(w.text()).toContain('子類載入失敗')
    resolveMain({ ...monthPivot })
    await flushPromises()
    expect(subCalls()).toHaveLength(1)
    expect(foodBtn(w).attributes('aria-expanded')).toBe('true')
    expect(w.text()).toContain('子類載入失敗')
  })
})
