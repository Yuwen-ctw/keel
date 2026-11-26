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
const def = { id: 'm1', kind: 'ratio', name: '儲蓄率', year: null, status: 'active' }

type Body = { rows: string[]; cols: string[]; category_ids?: string[]; from: string; to: string }
function setup(o: { pivotFn?: (body: Body) => unknown; defs?: unknown[]; evalRes?: unknown } = {}) {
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
    if (path === '/v1/metrics') return { items: o.defs ?? [def] }
    if (path === '/v1/metrics/m1/evaluate' && o.evalRes) return o.evalRes
    if (path === '/v1/metrics/m1/evaluate')
      return {
        definition: def,
        ratio: [
          { period: '2026-09', numerator: '10', denominator: '100', value: '0.1' },
          { period: '2026-10', numerator: '0', denominator: '0', value: null },
          { period: '2026-11', numerator: '-5', denominator: '100', value: '-0.05' },
        ],
        items: [],
        unmapped: [],
        excluded: { draft_count: 0 },
      }
    throw new Error('unexpected ' + path)
  })
}

describe('ReportsView', () => {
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

  it('樞紐 incomplete 時顯示缺匯率提示，切到指標後不殘留', async () => {
    setup({ pivotFn: () => ({ ...pivot, incomplete: true, missing: ['USDTWD'] }) })
    const w = mount(ReportsView)
    await flushPromises()
    expect(w.get('.warn').text()).toContain('部分外幣明細缺匯率，未計入')
    // 預設的指標評估沒有缺匯率：切到指標後不應殘留樞紐的提示
    await w.findAll('button').find((b) => b.text() === '指標')!.trigger('click')
    await flushPromises()
    expect(apiMock.mock.calls.some((c) => c[1] === '/v1/metrics/m1/evaluate')).toBe(true)
    expect(w.find('.warn').exists()).toBe(false)
  })

  it('指標 incomplete 時也顯示缺匯率提示', async () => {
    setup({ evalRes: { definition: def, ratio: [], items: [], unmapped: [], excluded: { draft_count: 0 }, incomplete: true, missing: ['USDTWD'] } })
    const w = mount(ReportsView)
    await flushPromises()
    expect(w.find('.warn').exists()).toBe(false)
    await w.findAll('button').find((b) => b.text() === '指標')!.trigger('click')
    await flushPromises()
    expect(w.get('.warn').text()).toContain('部分外幣明細缺匯率，未計入')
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

  it('指標：null 值顯示「—」並有 role=img 圖表', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await w.findAll('button').find((b) => b.text() === '指標')!.trigger('click')
    await flushPromises()
    const ev = apiMock.mock.calls.find((c) => c[1] === '/v1/metrics/m1/evaluate')!
    expect(ev[2].period).toBe('month')
    expect(w.find('svg[role="img"]').exists()).toBe(true)
    const rows = w.findAll('tbody tr')
    expect(rows).toHaveLength(3)
    expect(rows[1].text()).toContain('—')
    expect(rows[2].text()).toContain('−5%')
  })

  const btn = (w: ReturnType<typeof mount>, label: string) => w.findAll('button').find((b) => b.text() === label)!
  const pivotCalls = () => apiMock.mock.calls.filter((c) => c[1] === '/v1/reports/pivot' && c[2].rows[0] === 'category')

  it('切換區塊後再回來，期間選擇仍保留', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await btn(w, '去年').trigger('click')
    await flushPromises()
    await btn(w, '指標').trigger('click')
    await flushPromises()
    await btn(w, '樞紐分析').trigger('click')
    await flushPromises()
    expect(btn(w, '去年').attributes('aria-pressed')).toBe('true')
    expect(btn(w, '今年').attributes('aria-pressed')).toBe('false')
  })

  it('隱藏區塊不預先載入，第一次顯示時才載入', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    const paths = () => apiMock.mock.calls.map((c) => c[1] as string)
    expect(paths().some((p) => p.startsWith('/v1/metrics'))).toBe(false)
    await btn(w, '指標').trigger('click')
    await flushPromises()
    expect(paths().filter((p) => p === '/v1/metrics')).toHaveLength(1)
    await btn(w, '樞紐分析').trigger('click')
    await btn(w, '指標').trigger('click')
    await flushPromises()
    expect(paths().filter((p) => p === '/v1/metrics')).toHaveLength(1)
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

  it('長條圖：負值向下、null 不畫長條', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await btn(w, '指標').trigger('click')
    await flushPromises()
    expect(w.findAll('svg rect')).toHaveLength(2)
    expect(w.findAll('svg rect.pos')).toHaveLength(1)
    expect(w.findAll('svg rect.neg')).toHaveLength(1)
    const zero = Number(w.get('svg line').attributes('y1'))
    expect(Number(w.get('svg rect.neg').attributes('y'))).toBeCloseTo(zero)
    expect(Number(w.get('svg rect.pos').attributes('y'))).toBeLessThan(zero)
  })

  const reportDef = { id: 'm1', kind: 'report', name: '年度報告', year: 2026, status: 'active' }
  it('report 指標顯示項目表；沒有資料時顯示空狀態', async () => {
    setup({
      defs: [reportDef],
      evalRes: {
        definition: reportDef, ratio: [], unmapped: [], excluded: { draft_count: 0 },
        items: [{ period: '2026-10', item: '房租', amount: '12000' }],
      },
    })
    const w = mount(ReportsView)
    await flushPromises()
    await btn(w, '指標').trigger('click')
    await flushPromises()
    expect(w.find('svg').exists()).toBe(false)
    expect(w.findAll('tbody tr')).toHaveLength(1)
    expect(w.text()).toContain('房租')
    expect(w.text()).toContain('12,000')

    setup({ defs: [reportDef], evalRes: { definition: reportDef, ratio: [], items: [], unmapped: [], excluded: { draft_count: 0 } } })
    const w2 = mount(ReportsView)
    await flushPromises()
    await btn(w2, '指標').trigger('click')
    await flushPromises()
    expect(w2.text()).toContain('此期間沒有資料')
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

describe('ReportsView 指標定義', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
  })
  const cat = (id: string, kind: string, name: string) => ({ id, kind, name, parent_id: null, status: 'active', merged_into: null })
  const F = (o: object = {}) => ({ category_ids: [], tag_ids: [], natures: [], account_ids: [], ...o })
  const income = { sign: 1, source: 'income', filter: F({ category_ids: ['i1'] }) }
  const biz = { sign: -1, source: 'expense', filter: F({ natures: ['business_cost'] }) }
  const cons = { sign: -1, source: 'expense', filter: F({ natures: ['consumption'] }) }
  const savings = {
    id: 'm1', kind: 'ratio', name: '儲蓄率', year: null, status: 'active', items: [],
    denominator: [income, biz], numerator: [income, biz, cons],
  }
  const evalRes = (period: string) => ({
    definition: savings,
    ratio: [{ period: period === 'year' ? '2026' : '2026-11', numerator: '40000', denominator: '100000', value: '0.4' }],
    items: [], unmapped: [], excluded: { draft_count: 0 },
  })
  function setup(def: unknown = savings) {
    apiMock.mockImplementation(async (m: string, path: string, body?: { period?: string }) => {
      if (path === '/v1/categories?kind=income') return { items: [cat('i1', 'income', '薪資'), cat('i2', 'income', '獎金')] }
      if (path === '/v1/categories?kind=expense') return { items: [cat('e1', 'expense', '餐飲'), cat('e2', 'expense', '交通')] }
      if (path.startsWith('/v1/categories')) return { items: [] }
      if (path === '/v1/reports/pivot') return pivot
      if (path === '/v1/metrics') return { items: [def] }
      if (m === 'PUT') return { ...(def as object), ...(body as object), id: 'm1', status: 'active' }
      if (path === '/v1/metrics/m1/evaluate') return evalRes(body!.period!)
      throw new Error('unexpected ' + path)
    })
  }
  const open = async (w: ReturnType<typeof mount>) => {
    await w.findAll('button').find((b) => b.text() === '指標')!.trigger('click')
    await flushPromises()
  }

  it('分段只有樞紐分析與指標', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    const segs = w.findAll('.seg button').map((b) => b.text())
    expect(segs).toEqual(['樞紐分析', '指標'])
    expect(w.text()).not.toContain('淨值變化')
  })

  it('說明文字與計入類型名稱；未指定顯示「全部」', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await open(w)
    expect(w.get('[data-testid="metric-formula"]').text()).toBe('儲蓄率 = （計入的收入 − 營業成本 − 計入的消費） ÷ （計入的收入 − 營業成本）')
    expect(w.get('[data-testid="scope-income"]').text()).toBe('薪資')
    expect(w.get('[data-testid="scope-consume"]').text()).toBe('全部')
  })

  it('切到「年」：以 period=year 重新評估', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await open(w)
    await w.findAll('button').find((b) => b.text() === '年')!.trigger('click')
    await flushPromises()
    const last = apiMock.mock.calls.filter((c) => c[1] === '/v1/metrics/m1/evaluate').at(-1)!
    expect(last[2].period).toBe('year')
    expect(w.findAll('tbody tr')[0].text()).toContain('2026')
    expect(w.findAll('tbody tr')[0].text()).toContain('40,000')
    expect(w.findAll('tbody tr')[0].text()).toContain('40%')
  })

  it('修改：勾選後 PUT 只改收入與消費項的 category_ids，其餘保留，並重新計算', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await open(w)
    await w.get('[data-testid="metric-edit"]').trigger('click')
    await flushPromises()
    const boxes = Array.from(document.body.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'))
    expect(boxes.map((b) => b.checked)).toEqual([true, false, false, false])
    // 收入：再勾獎金；消費：勾餐飲
    boxes[1].click()
    boxes[2].click()
    await flushPromises()
    const before = apiMock.mock.calls.filter((c) => c[1] === '/v1/metrics/m1/evaluate').length
    const form = document.body.querySelector('form')!
    form.dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    const put = apiMock.mock.calls.find((c) => c[0] === 'PUT')!
    expect(put[1]).toBe('/v1/metrics/m1')
    const body = put[2]
    expect(body).toMatchObject({ kind: 'ratio', name: '儲蓄率', year: null, items: [] })
    const ids = (t: { filter: { category_ids: string[] } }) => t.filter.category_ids
    expect(body.denominator.map(ids)).toEqual([['i1', 'i2'], []])
    expect(body.numerator.map(ids)).toEqual([['i1', 'i2'], [], ['e1']])
    expect(body.numerator[2].filter.natures).toEqual(['consumption'])
    expect(body.numerator[1].filter.natures).toEqual(['business_cost'])
    expect(apiMock.mock.calls.filter((c) => c[1] === '/v1/metrics/m1/evaluate').length).toBe(before + 1)
    expect(w.get('[data-testid="scope-income"]').text()).toBe('薪資、獎金')
    expect(w.get('[data-testid="scope-consume"]').text()).toBe('餐飲')
  })

  it('超出可編輯結構（含標籤篩選）：只顯示、沒有修改按鈕', async () => {
    const odd = { ...savings, numerator: [income, { ...cons, filter: F({ natures: ['consumption'], tag_ids: ['t1'] }) }] }
    setup(odd)
    const w = mount(ReportsView)
    await flushPromises()
    await open(w)
    expect(w.find('[data-testid="metric-formula"]').exists()).toBe(true)
    expect(w.find('[data-testid="metric-edit"]').exists()).toBe(false)
  })

  it('年檢視：長條圖提示用「年」', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await open(w)
    await w.findAll('button').find((b) => b.text() === '年')!.trigger('click')
    await flushPromises()
    expect(w.get('svg rect title').text()).toBe('2026年 40%')
  })

  it('分類尚未載入時不提供修改', async () => {
    setup()
    apiMock.mockImplementation(async (_m: string, path: string, body?: { period?: string }) => {
      if (path.startsWith('/v1/categories')) throw new ApiError(500, 'internal', 'x')
      if (path === '/v1/reports/pivot') return pivot
      if (path === '/v1/metrics') return { items: [savings] }
      return evalRes(body!.period!)
    })
    const w = mount(ReportsView)
    await flushPromises()
    await open(w)
    expect(w.find('[data-testid="metric-formula"]').exists()).toBe(true)
    expect(w.find('[data-testid="metric-edit"]').exists()).toBe(false)
  })
})
