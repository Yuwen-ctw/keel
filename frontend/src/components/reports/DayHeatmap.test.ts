import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import DayHeatmap from './DayHeatmap.vue'
import { resetCatalog } from '../../lib/catalog'
import type { PanelTarget, PivotBody } from './types'

const TODAY = '2026-11-27'
const dayPivot = {
  cells: [
    { row: [], col: ['2026-11-03'], value: '100' },
    { row: [], col: ['2026-11-05'], value: '400' },
    { row: [], col: ['2026-11-06'], value: '-50' },
  ],
  row_totals: {},
  col_totals: {},
  total: '450',
  excluded: { draft_count: 2, draft_amount: '10' },
}

function setup() {
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/v1/categories'))
      return {
        items: [
          { id: 'c-life', kind: 'expense', name: '生活', parent_id: null, status: 'active', merged_into: null },
          { id: 'c-food', kind: 'expense', name: '伙食', parent_id: 'c-life', status: 'active', merged_into: null },
          { id: 'c-old', kind: 'expense', name: '舊分類', parent_id: null, status: 'active', merged_into: 'c-life' },
          { id: 'c2', kind: 'expense', name: '交通', parent_id: null, status: 'active', merged_into: null },
        ],
      }
    if (path === '/v1/reports/pivot') return dayPivot
    throw new Error('unexpected ' + path)
  })
}
const pivotBodies = () => apiMock.mock.calls.filter((c) => c[1] === '/v1/reports/pivot').map((c) => c[2] as PivotBody)
const mountMap = (category = '') => mount(DayHeatmap, { props: { month: '2026-11', category, today: TODAY } })

describe('DayHeatmap', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
  })

  it('查詢該月每日金額；摘要為合計、日均（本月到今天）與最高的一天', async () => {
    setup()
    const w = mountMap()
    await flushPromises()
    expect(pivotBodies()[0]).toMatchObject({ from: '2026-11-01', to: TODAY, rows: [], cols: ['day'], category_ids: [] })
    const s = w.get('[data-testid="summary"]').text()
    expect(s).toContain('合計 450')
    expect(s).toContain('日均 17')
    expect(s).toContain('最高 11/05 400')
    expect(w.text()).toContain('已排除 2 筆草稿')
  })

  it('色階依當月最高比例；非正數與沒有支出的日子不上色', async () => {
    setup()
    const w = mountMap()
    await flushPromises()
    const cell = (d: string) => w.get(`[data-day="${d}"]`)
    expect(cell('2026-11-05').classes()).toContain('lv4')
    expect(cell('2026-11-03').classes()).toContain('lv1')
    expect(cell('2026-11-06').classes().some((c) => c.startsWith('lv'))).toBe(false)
    expect(cell('2026-11-04').classes().some((c) => c.startsWith('lv'))).toBe(false)
    expect(cell('2026-11-05').text()).toContain('400')
  })

  it('分類選單：全部、大類與小類，不含已合併的分類；選擇後以該分類查詢', async () => {
    setup()
    const w = mountMap()
    await flushPromises()
    const opts = w.findAll('option').map((o) => o.text())
    expect(opts).toEqual(['全部', '生活', '伙食', '交通'])
    await w.get('select').setValue('c-food')
    expect(w.emitted('update:category')![0]).toEqual(['c-food'])
    await w.setProps({ category: 'c-food' })
    await flushPromises()
    expect(pivotBodies().at(-1)!.category_ids).toEqual(['c-food'])
  })

  it('點有支出的日子開面板（只有明細）；未來與沒有支出的日子不可點', async () => {
    setup()
    const w = mountMap('c-food')
    await flushPromises()
    await w.get('[data-day="2026-11-05"]').trigger('click')
    const t = w.emitted('open')![0][0] as PanelTarget
    expect(t).toEqual({
      title: '伙食 · 2026/11/05', amount: '400', from: '2026-11-05', to: '2026-11-05',
      categoryIds: ['c-food'], direct: false, bars: null, view: null,
    })
    expect(w.get('[data-day="2026-11-28"]').element.tagName).not.toBe('BUTTON')
    expect(w.get('[data-day="2026-11-04"]').element.tagName).not.toBe('BUTTON')
  })
})

describe('DayHeatmap 審查修正', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
  })

  it('本月只查到今天，未來日期不計入', async () => {
    setup()
    mountMap()
    await flushPromises()
    expect(pivotBodies()[0]).toMatchObject({ from: '2026-11-01', to: TODAY })
  })

  it('已封存分類：選單仍顯示該分類，面板標題用分類名稱', async () => {
    setup()
    const base = apiMock.getMockImplementation()!
    apiMock.mockImplementation(async (m: string, path: string, body?: unknown) => {
      if (path.startsWith('/v1/categories'))
        return { items: [{ id: 'c-arch', kind: 'expense', name: '舊車', parent_id: null, status: 'archived', merged_into: null }] }
      return base(m, path, body)
    })
    const w = mountMap('c-arch')
    await flushPromises()
    expect((w.get('select').element as HTMLSelectElement).value).toBe('c-arch')
    await w.get('[data-day="2026-11-05"]').trigger('click')
    expect((w.emitted('open')![0][0] as PanelTarget).title).toBe('舊車 · 2026/11/05')
  })
})
