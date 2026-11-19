import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import ReportsView from './ReportsView.vue'
import { resetCatalog } from '../lib/catalog'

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

function setup() {
  apiMock.mockImplementation(async (_m: string, path: string, body?: { rows?: string[] }) => {
    if (path.startsWith('/v1/categories'))
      return {
        items: [
          { id: 'c1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null },
          { id: 'c2', kind: 'expense', name: '交通', parent_id: null, status: 'active', merged_into: null },
        ],
      }
    if (path === '/v1/reports/pivot') return body?.rows?.[0] === 'subcategory' ? subPivot : pivot
    if (path === '/v1/metrics') return { items: [def] }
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
    if (path.startsWith('/v1/reports/net-worth-change'))
      return {
        from: '2026-01-01', to: '2026-11-19', start: '100000', end: '150000', change: '50000',
        investment_change: '20000', other: '30000', incomplete: false, excluded: { draft_count: 0 },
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
    expect(t).toContain('NT$5,000')
    expect(t).toContain('NT$5,500')
    expect(t).toContain('已排除 1 筆草稿')
    const call = apiMock.mock.calls.find((c) => c[1] === '/v1/reports/pivot')!
    expect(call[2]).toMatchObject({ rows: ['category'], cols: ['month'] })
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
    expect(w.text()).toContain('NT$1,200')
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

  it('淨值變化顯示五個數字', async () => {
    setup()
    const w = mount(ReportsView)
    await flushPromises()
    await w.findAll('button').find((b) => b.text() === '淨值變化')!.trigger('click')
    await flushPromises()
    const t = w.text()
    for (const s of ['NT$100,000', 'NT$150,000', '+NT$50,000', '+NT$20,000', '+NT$30,000']) expect(t).toContain(s)
  })
})
