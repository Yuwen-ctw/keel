import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import CellPanel from './CellPanel.vue'
import type { PanelTarget, PivotBody } from './types'

const TODAY = '2026-11-27'
const monthTarget: PanelTarget = {
  title: '伙食 · 2026/11',
  amount: '9860',
  from: '2026-11-01',
  to: '2026-11-30',
  categoryIds: ['c1'],
  direct: false,
  bars: 'day',
  view: { mode: 'day', month: '2026-11', category: 'c1' },
}
const item = (id: string, amount: string, currency = 'TWD') => ({
  line_id: id, event_id: 'e' + id, date: '2026-11-05', amount, currency, amount_twd: currency === 'TWD' ? amount : null,
  category_id: 'c1', category_name: '伙食', parent_name: '', item: '午餐' + id, merchant: '店' + id, note: '', source_type: '',
})

function setup(o: { pages?: Record<string, unknown> } = {}) {
  apiMock.mockImplementation(async (_m: string, path: string, body?: PivotBody) => {
    if (path === '/v1/reports/pivot') {
      const col = body!.cols[0]
      const cells =
        col === 'day'
          ? [
              { row: body!.rows.length ? ['(未細分)'] : [], col: ['2026-11-05'], value: '400' },
              { row: body!.rows.length ? ['外食'] : [], col: ['2026-11-06'], value: '999' },
            ]
          : [{ row: [], col: ['2025-03'], value: '100' }]
      return { cells, row_totals: {}, col_totals: {}, total: '0', excluded: { draft_count: 0, draft_amount: '0' } }
    }
    if (path.startsWith('/v1/expenses')) {
      const before = new URLSearchParams(path.split('?')[1]).get('before') ?? ''
      return o.pages?.[before] ?? { items: [item('1', '300')], next: '', totals: { count: 1, by_currency: [] } }
    }
    throw new Error('unexpected ' + path)
  })
}
const mountPanel = (target: PanelTarget | null) =>
  mount(CellPanel, { props: { target, today: TODAY }, global: { stubs: { teleport: true } } })
const expenseCalls = () =>
  apiMock.mock.calls.filter((c) => (c[1] as string).startsWith('/v1/expenses')).map((c) => new URLSearchParams((c[1] as string).split('?')[1]))
const btn = (w: ReturnType<typeof mount>, label: string) => w.findAll('button').find((b) => b.text() === label)

describe('CellPanel', () => {
  beforeEach(() => {
    apiMock.mockReset()
  })

  it('標題含分類、期間與金額；預設顯示長條圖，本月到今天', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(w.text()).toContain('伙食 · 2026/11　9,860')
    expect(w.findAll('rect.bar')).toHaveLength(27)
    expect(btn(w, '長條圖')!.attributes('aria-pressed')).toBe('true')
    expect(expenseCalls()).toHaveLength(0)
  })

  it('過去月份為整月', async () => {
    setup()
    const w = mountPanel({ ...monthTarget, from: '2026-10-01', to: '2026-10-31', view: { mode: 'day', month: '2026-10', category: 'c1' } })
    await flushPromises()
    expect(w.findAll('rect.bar')).toHaveLength(31)
  })

  it('切到明細：依金額排序、帶期間與分類', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    await btn(w, '明細')!.trigger('click')
    await flushPromises()
    const q = expenseCalls()[0]
    expect(q.get('sort')).toBe('amount')
    expect(q.get('category_ids')).toBe('c1')
    expect(q.get('from')).toBe('2026-11-01')
    expect(q.get('to')).toBe('2026-11-30')
    expect(q.has('direct')).toBe(false)
    expect(w.text()).toContain('店1')
    expect(w.text()).toContain('午餐1')
  })

  it('點長條：切到明細，只列那一天', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    expect(btn(w, '明細')!.attributes('aria-pressed')).toBe('true')
    const q = expenseCalls()[0]
    expect(q.get('from')).toBe('2026-11-05')
    expect(q.get('to')).toBe('2026-11-05')
  })

  it('(未細分)：長條圖以小類分列並只取 (未細分)，明細帶 direct', async () => {
    setup()
    const w = mountPanel({ ...monthTarget, direct: true })
    await flushPromises()
    const body = apiMock.mock.calls.find((c) => c[1] === '/v1/reports/pivot')![2] as PivotBody
    expect(body.rows).toEqual(['subcategory'])
    expect(w.findAll('rect.top')).toHaveLength(1)
    expect(w.findAll('rect.bar')[4].classes('top')).toBe(true) // 11/05 的 400，不是外食的 999
    await btn(w, '明細')!.trigger('click')
    await flushPromises()
    expect(expenseCalls()[0].get('direct')).toBe('true')
  })

  it('捲到底載入下一頁；外幣顯示原幣', async () => {
    setup({
      pages: {
        '': { items: [item('1', '300')], next: 'x', totals: { count: 2, by_currency: [] } },
        x: { items: [item('2', '5', 'USD')], next: '', totals: { count: 2, by_currency: [] } },
      },
    })
    const w = mountPanel({ ...monthTarget, bars: null, view: null })
    await flushPromises()
    const list = w.get('.list')
    Object.defineProperty(list.element, 'scrollHeight', { value: 500, configurable: true })
    Object.defineProperty(list.element, 'clientHeight', { value: 300, configurable: true })
    ;(list.element as HTMLElement).scrollTop = 200
    await list.trigger('scroll')
    await list.trigger('scroll')
    await flushPromises()
    expect(expenseCalls()).toHaveLength(2)
    expect(expenseCalls()[1].get('before')).toBe('x')
    expect(w.text()).toContain('店1')
    expect(w.text()).toContain('US$5')
  })

  it('只有明細的面板：沒有切換與檢視', async () => {
    setup()
    const w = mountPanel({ ...monthTarget, bars: null, view: null })
    await flushPromises()
    expect(btn(w, '長條圖')).toBeUndefined()
    expect(w.text()).not.toContain('檢視')
    expect(expenseCalls()).toHaveLength(1)
  })

  it('年格：每月長條，點月份只列該月', async () => {
    setup()
    const w = mountPanel({
      ...monthTarget, title: '伙食 · 2025', from: '2025-01-01', to: '2025-12-31', bars: 'month', view: { mode: 'month', year: 2025 },
    })
    await flushPromises()
    expect(w.findAll('rect.bar')).toHaveLength(12)
    await w.findAll('.hit')[2].trigger('click')
    await flushPromises()
    expect(expenseCalls()[0].get('from')).toBe('2025-03-01')
    expect(expenseCalls()[0].get('to')).toBe('2025-03-31')
  })

  it('檢視 › 送出 view 並關閉', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    await btn(w, '檢視 ›')!.trigger('click')
    expect(w.emitted('view')![0]).toEqual([monthTarget.view])
    expect(w.emitted('close')).toBeTruthy()
  })
})

describe('CellPanel 審查修正', () => {
  beforeEach(() => {
    apiMock.mockReset()
  })

  it('明細載入中切回長條圖再點長條：只顯示那一天，舊回應被丟棄', async () => {
    let resolveFirst: (v: unknown) => void = () => {}
    let n = 0
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path === '/v1/reports/pivot')
        return { cells: [], row_totals: {}, col_totals: {}, total: '0', excluded: { draft_count: 0, draft_amount: '0' } }
      n++
      if (n === 1) return new Promise((r) => (resolveFirst = r))
      return { items: [item('day', '50')], next: '', totals: { count: 1, by_currency: [] } }
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    await btn(w, '明細')!.trigger('click')
    await btn(w, '長條圖')!.trigger('click')
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    resolveFirst({ items: [item('month', '999')], next: 'm', totals: { count: 1, by_currency: [] } })
    await flushPromises()
    const q = expenseCalls().at(-1)!
    expect(q.get('from')).toBe('2026-11-05')
    expect(w.text()).toContain('店day')
    expect(w.text()).not.toContain('店month')
  })

  it('長條圖資料缺匯率時顯示提示', async () => {
    apiMock.mockImplementation(async () => ({
      cells: [], row_totals: {}, col_totals: {}, total: '0', excluded: { draft_count: 0, draft_amount: '0' }, incomplete: true, missing: ['USDTWD'],
    }))
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(w.text()).toContain('部分外幣明細缺匯率，未計入')
  })
})
