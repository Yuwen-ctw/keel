import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import ReportsView from './ReportsView.vue'
import { resetCatalog } from '../lib/catalog'
import { ApiError } from '../lib/api'

const pivot = {
  cells: [
    { row: ['餐飲'], col: ['2026-10'], value: '3000' },
    { row: ['餐飲'], col: ['2026-11'], value: '2000' },
    { row: ['交通'], col: ['2026-11'], value: '500' },
  ],
  row_totals: { 餐飲: '5000', 交通: '500' },
  col_totals: { '2026-10': '3000', '2026-11': '2500' },
  total: '5500',
  excluded: { draft_count: 1, draft_amount: '100' },
  basis: { line_count: 3, from: '2026-01-01', to: '2026-11-19' },
}
const subPivot = {
  cells: [{ row: ['外食'], col: ['2026-11'], value: '1200' }],
  row_totals: { 外食: '1200' },
  col_totals: { '2026-11': '1200' },
  total: '1200',
  excluded: { draft_count: 0, draft_amount: '0' },
  basis: { line_count: 1, from: '2026-01-01', to: '2026-11-19' },
}
type Body = { rows: string[]; cols: string[]; category_ids?: string[]; from: string; to: string }
function setup(o: { pivotFn?: (body: Body) => unknown } = {}) {
  apiMock.mockImplementation(async (_m: string, path: string, body?: Body) => {
    if (path.startsWith('/v1/categories'))
      return {
        items: [
          { id: 'c1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null },
          { id: 'c2', kind: 'expense', name: '交通', parent_id: null, status: 'active', merged_into: null },
        ],
      }
    if (path === '/v1/reports/pivot') {
      if (o.pivotFn) return o.pivotFn(body!)
      return body?.rows?.[0] === 'subcategory' ? subPivot : pivot
    }
    throw new Error('unexpected ' + path)
  })
}

describe('ReportsView', () => {
  const btn = (w: ReturnType<typeof mount>, label: string) => w.findAll('button').find((b) => b.text() === label)!
  const pivotCalls = () => apiMock.mock.calls.filter((c) => c[1] === '/v1/reports/pivot' && c[2].rows[0] === 'category')
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
  })

  it('樞紐：列出分類與合計，顯示已排除草稿', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    const t = w.text()
    expect(t).toContain('餐飲')
    expect(t).toContain('交通')
    expect(t).toContain('5,000')
    expect(t).toContain('5,500')
    expect(t).toContain('已排除 1 筆草稿')
    const call = apiMock.mock.calls.find((c) => c[1] === '/v1/reports/pivot')!
    expect(call[2]).toMatchObject({ rows: ['category'], cols: ['month'] })
  })

  it('樞紐 incomplete 時顯示缺匯率提示', async () => {
    setup({ pivotFn: () => ({ ...pivot, incomplete: true, missing: ['USDTWD'] }) })
    const w = mount(ReportsView)
    await flushPromises()
    expect(w.get('.warn').text()).toContain('部分外幣明細缺匯率，未計入')
  })

  it('沒有分頁切換', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    expect(w.find('[aria-label="報表種類"]').exists()).toBe(false)
    expect(w.text()).not.toContain('指標')
  })

  it('點分類以 category_ids 查子類', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await w.findAll('button').find((b) => b.text().includes('餐飲'))!.trigger('click')
    await flushPromises()
    const sub = apiMock.mock.calls.filter((c) => c[1] === '/v1/reports/pivot' && c[2].rows[0] === 'subcategory')
    expect(sub).toHaveLength(1)
    expect(sub[0][2].category_ids).toEqual(['c1'])
    expect(w.text()).toContain('外食')
    expect(w.text()).toContain('1,200')
  })

  it('舊的樞紐回應晚到時被丟棄', async () => {
    const pending: ((v: unknown) => void)[] = []
    setup({ pivotFn: (b) => (b.rows[0] === 'category' ? new Promise((r) => pending.push(r)) : subPivot) })
    const w = mount(ReportsView)
    await flushPromises()
    await btn(w, '去年').trigger('click')
    await flushPromises()
    expect(pending).toHaveLength(2)
    pending[1](pivot)
    await flushPromises()
    pending[0]({ ...pivot, cells: [{ row: ['舊分類'], col: ['2026-01'], value: '1' }], row_totals: { 舊分類: '1' } })
    await flushPromises()
    expect(w.text()).toContain('餐飲')
    expect(w.text()).not.toContain('舊分類')
  })

  it('按年：以年份為欄標題並送出 cols year', async () => {
    setup({
      pivotFn: (b) =>
        b.cols[0] === 'year'
          ? { ...pivot, cells: [{ row: ['餐飲'], col: ['2025'], value: '9' }, { row: ['餐飲'], col: ['2026'], value: '8' }], col_totals: { '2025': '9', '2026': '8' } }
          : pivot,
    })
    const w = mount(ReportsView)
    await flushPromises()
    await btn(w, '按年').trigger('click')
    await flushPromises()
    expect(pivotCalls().at(-1)![2].cols).toEqual(['year'])
    expect(w.findAll('thead th').map((h) => h.text())).toEqual(['分類', '2025', '2026', '合計'])
  })

  it('自訂期間：起日晚於迄日顯示提示且不查詢，修正後送出查詢', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await btn(w, '自訂').trigger('click')
    await flushPromises()
    await w.get('input[aria-label="迄日"]').setValue('2026-02-01')
    await flushPromises()
    const before = pivotCalls().length
    await w.get('input[aria-label="起日"]').setValue('2026-03-01')
    await flushPromises()
    expect(w.text()).toContain('開始日不可晚於結束日')
    expect(pivotCalls().length).toBe(before)
    await w.get('input[aria-label="起日"]').setValue('2026-01-15')
    await flushPromises()
    expect(w.text()).not.toContain('開始日不可晚於結束日')
    const last = pivotCalls().at(-1)![2]
    expect(last.from).toBe('2026-01-15')
    expect(last.to).toBe('2026-02-01')
  })

  it('樞紐失敗顯示錯誤，重試後成功', async () => {
    let n = 0
    setup({
      pivotFn: (b) => {
        if (b.rows[0] === 'category' && n++ === 0) throw new ApiError(500, 'internal', 'x')
        return pivot
      },
    })
    const w = mount(ReportsView)
    await flushPromises()
    expect(w.text()).toContain('載入失敗')
    await btn(w, '重試').trigger('click')
    await flushPromises()
    expect(w.text()).not.toContain('載入失敗')
    expect(w.text()).toContain('5,500')
  })

  it('重新查詢時顯示更新中並以新資料的欄維度標示', async () => {
    let release: (v: unknown) => void = () => {}
    setup({ pivotFn: (b) => (b.cols[0] === 'year' ? new Promise((r) => (release = r)) : pivot) })
    const w = mount(ReportsView)
    await flushPromises()
    await btn(w, '按年').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('更新中…')
    expect(w.findAll('thead th').map((h) => h.text())).toContain('26/10')
    release({ ...pivot, cells: [{ row: ['餐飲'], col: ['2026'], value: '5' }], col_totals: { '2026': '5' } })
    await flushPromises()
    expect(w.text()).not.toContain('更新中…')
    expect(w.findAll('thead th').map((h) => h.text())).toContain('2026')
  })
})
