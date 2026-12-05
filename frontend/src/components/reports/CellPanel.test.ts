import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import CellPanel from './CellPanel.vue'
import { queryPivot, type PanelTarget, type PivotBody } from './types'
import { clearQueryCache } from '../../lib/queryCache'
import { formatMoney } from '../../lib/money'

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
const yearTarget: PanelTarget = {
  ...monthTarget,
  title: '伙食 · 2025',
  from: '2025-01-01',
  to: '2025-12-31',
  bars: 'month',
  view: { mode: 'month', year: 2025 },
}
const item = (id: string, amount: string, currency = 'TWD') => ({
  line_id: id, event_id: 'e' + id, date: '2026-11-05', amount, currency, amount_twd: currency === 'TWD' ? amount : null,
  category_id: 'c1', category_name: '伙食', parent_name: '', item: '午餐' + id, merchant: '店' + id, note: '', source_type: '',
})
const page = (items: ReturnType<typeof item>[], next = '') => ({ items, next, totals: { count: items.length, by_currency: [] } })
type Cell = { row: string[]; col: string[]; value: string }
const pivotOf = (cells: Cell[], extra: object = {}) => ({
  cells, row_totals: {}, col_totals: {}, total: '0', excluded: { draft_count: 0, draft_amount: '0' }, ...extra,
})

// 預設長條：11/05=400（未細分）、11/06=999（外食）；年格 2025-03=1200
function defaultCells(body: PivotBody): Cell[] {
  if (body.cols[0] === 'month') return [{ row: [], col: ['2025-03'], value: '1200' }]
  return [
    { row: body.rows.length ? ['(未細分)'] : [], col: ['2026-11-05'], value: '400' },
    { row: body.rows.length ? ['外食'] : [], col: ['2026-11-06'], value: '999' },
  ]
}

function setup(o: {
  pivot?: (body: PivotBody) => unknown
  expenses?: (q: URLSearchParams) => unknown
} = {}) {
  apiMock.mockImplementation(async (_m: string, path: string, body?: PivotBody) => {
    if (path === '/v1/reports/pivot') return o.pivot ? o.pivot(body!) : pivotOf(defaultCells(body!))
    if (path.startsWith('/v1/expenses')) {
      const q = new URLSearchParams(path.split('?')[1])
      return o.expenses ? o.expenses(q) : page([item('1', '300')])
    }
    throw new Error('unexpected ' + path)
  })
}

let ioCallback: ((e: { isIntersecting: boolean }[]) => void) | null = null
const mountPanel = (target: PanelTarget | null) =>
  mount(CellPanel, { props: { target, today: TODAY }, global: { stubs: { teleport: true } } })
const expenseCalls = () =>
  apiMock.mock.calls.filter((c) => (c[1] as string).startsWith('/v1/expenses')).map((c) => new URLSearchParams((c[1] as string).split('?')[1]))
const lastRange = () => {
  const q = expenseCalls().at(-1)!
  return [q.get('from'), q.get('to')]
}
const btn = (w: ReturnType<typeof mount>, label: string) => w.findAll('button').find((b) => b.text() === label)
const focus = (w: ReturnType<typeof mount>) => w.get('.focus').text()
const pressed = (w: ReturnType<typeof mount>) => w.findAll('.hit').map((h) => h.attributes('aria-pressed'))

beforeEach(() => {
  apiMock.mockReset()
  clearQueryCache()
  ioCallback = null
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      constructor(cb: (e: { isIntersecting: boolean }[]) => void) {
        ioCallback = cb
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
})

describe('CellPanel 版面與預設選取', () => {
  it('標題含分類、期間與金額；長條本月到今天；沒有分頁按鈕', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(w.text()).toContain('伙食 · 2026/11　9,860')
    expect(w.findAll('rect.bar')).toHaveLength(27)
    expect(btn(w, '長條圖')).toBeUndefined()
    expect(btn(w, '明細')).toBeUndefined()
  })

  it('過去月份為整月', async () => {
    setup()
    const w = mountPanel({ ...monthTarget, from: '2026-10-01', to: '2026-10-31', view: { mode: 'day', month: '2026-10', category: 'c1' } })
    await flushPromises()
    expect(w.findAll('rect.bar')).toHaveLength(31)
  })

  it('預設選取最高的長條並載入它的明細', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    const q = expenseCalls()[0]
    expect([q.get('from'), q.get('to')]).toEqual(['2026-11-06', '2026-11-06'])
    expect(q.get('sort')).toBe('amount')
    expect(q.get('category_ids')).toBe('c1')
    expect(q.has('direct')).toBe(false)
    expect(focus(w)).toContain('11/06（五）')
    expect(focus(w)).toContain('999')
    expect(pressed(w)[5]).toBe('true')
    expect(w.text()).toContain('店1')
    expect(w.text()).toContain('午餐1')
  })

  it('同額取較早者', async () => {
    setup({
      pivot: () => pivotOf([
        { row: [], col: ['2026-11-05'], value: '500' },
        { row: [], col: ['2026-11-06'], value: '500' },
      ]),
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(lastRange()).toEqual(['2026-11-05', '2026-11-05'])
    expect(pressed(w)[4]).toBe('true')
  })

  it('全部小於等於 0 時預設整段', async () => {
    setup({ pivot: () => pivotOf([{ row: [], col: ['2026-11-05'], value: '-20' }]) })
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(lastRange()).toEqual(['2026-11-01', '2026-11-30'])
    expect(btn(w, '整月')!.attributes('aria-pressed')).toBe('true')
    expect(pressed(w).every((p) => p === 'false')).toBe(true)
    // 沒選過長條時不出現選取期間那一段；點長條後才出現
    expect(w.findAll('.segbtn')).toHaveLength(1)
    await w.findAll('.hit')[2].trigger('click')
    await flushPromises()
    expect(btn(w, '11/03（二）')!.attributes('aria-pressed')).toBe('true')
  })
})

describe('CellPanel 互動', () => {
  it('點另一根長條：選取改變並留在面板內', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    expect(lastRange()).toEqual(['2026-11-05', '2026-11-05'])
    expect(focus(w)).toContain('11/05（四）')
    expect(focus(w)).toContain('400')
    expect(w.findAll('rect.bar')).toHaveLength(27)
  })

  it('整段：明細為整月、取消選取、顯示日均；點第一段回到上次選取', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    await btn(w, '整月')!.trigger('click')
    await flushPromises()
    expect(lastRange()).toEqual(['2026-11-01', '2026-11-30'])
    expect(pressed(w).every((p) => p === 'false')).toBe(true)
    expect(focus(w)).toContain('2026/11 整月')
    expect(focus(w)).toContain('1,399')
    expect(focus(w)).toContain('日均 52') // 1399 ÷ 27
    // 回到上次選取：該期間的明細已快取，立即顯示不再請求
    const calls = expenseCalls().length
    await btn(w, '11/06（五）')!.trigger('click')
    await flushPromises()
    expect(expenseCalls()).toHaveLength(calls)
    expect(pressed(w)[5]).toBe('true')
    expect(w.text()).toContain('店1')
  })

  it('年格：每月長條，預設選最高的月份；全年顯示月均', async () => {
    setup()
    const w = mountPanel(yearTarget)
    await flushPromises()
    expect(w.findAll('rect.bar')).toHaveLength(12)
    expect(lastRange()).toEqual(['2025-03-01', '2025-03-31'])
    expect(focus(w)).toContain('2025/03')
    await btn(w, '全年')!.trigger('click')
    await flushPromises()
    expect(focus(w)).toContain('2025 全年')
    expect(focus(w)).toContain('月均 100')
  })

  it('今年的月均分母為 1 月到本月', async () => {
    setup({ pivot: () => pivotOf([{ row: [], col: ['2026-03'], value: '1100' }]) })
    const w = mountPanel({ ...yearTarget, from: '2026-01-01', to: '2026-11-27', view: { mode: 'month', year: 2026 } })
    await flushPromises()
    await btn(w, '全年')!.trigger('click')
    expect(focus(w)).toContain('月均 100') // 1100 ÷ 11
  })

  it('(未細分)：長條只取未細分，明細帶 direct；缺匯率提示同時顯示', async () => {
    setup({ pivot: (body) => pivotOf(defaultCells(body), { incomplete: true, missing: ['USDTWD'] }) })
    const w = mountPanel({ ...monthTarget, direct: true })
    await flushPromises()
    const body = apiMock.mock.calls.find((c) => c[1] === '/v1/reports/pivot')![2] as PivotBody
    expect(body.rows).toEqual(['subcategory'])
    expect(lastRange()).toEqual(['2026-11-05', '2026-11-05']) // 400，不是外食的 999
    expect(expenseCalls().at(-1)!.get('direct')).toBe('true')
    expect(w.text()).toContain('部分外幣明細缺匯率，未計入')
  })

  it('換儲存格時依新長條重新預設選取', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    await w.setProps({ target: yearTarget })
    await flushPromises()
    expect(lastRange()).toEqual(['2025-03-01', '2025-03-31'])
    expect(focus(w)).toContain('2025/03')
  })
})

describe('CellPanel 狀態', () => {
  it('長條圖載入中：骨架、焦點列為 —、不載明細', async () => {
    setup({ pivot: () => new Promise(() => {}) })
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(w.find('.skeleton').exists()).toBe(true)
    expect(focus(w)).toContain('—')
    expect(focus(w)).not.toContain('0')
    expect(expenseCalls()).toHaveLength(0)
  })

  it('長條圖載入失敗：重試，明細區不顯示；重試成功走預設選取', async () => {
    let fail = true
    setup({
      pivot: (body) => {
        if (fail) throw new Error('x')
        return pivotOf(defaultCells(body))
      },
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(w.text()).toContain('載入失敗')
    expect(w.find('.rows').exists()).toBe(false)
    expect(w.text()).not.toContain('沒有支出')
    expect(expenseCalls()).toHaveLength(0)
    fail = false
    await btn(w, '重試')!.trigger('click')
    await flushPromises()
    expect(lastRange()).toEqual(['2026-11-06', '2026-11-06'])
  })

  it('明細載入失敗：長條圖照常，明細區顯示重試', async () => {
    setup({
      expenses: () => {
        throw new Error('x')
      },
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(w.findAll('rect.bar')).toHaveLength(27)
    expect(w.text()).toContain('載入失敗')
    expect(btn(w, '重試')).toBeDefined()
  })

  it('快速切換選取：只顯示最後一次選取的明細', async () => {
    let resolveFirst: (v: unknown) => void = () => {}
    setup({
      expenses: (q) => {
        if (q.get('from') === '2026-11-06') return new Promise((r) => (resolveFirst = r))
        return page([item('day5', '50')])
      },
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    resolveFirst(page([item('day6', '999')], 'm'))
    await flushPromises()
    expect(w.text()).toContain('店day5')
    expect(w.text()).not.toContain('店day6')
  })

  it('面板高度固定', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(w.find('.panel').classes()).toContain('fixed')
  })

  it('第一次載入明細顯示「載入中」', async () => {
    setup({ expenses: () => new Promise(() => {}) })
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(w.text()).toContain('載入中')
  })

  it('切換選取時保留淡化的舊明細，不顯示「載入中」，回來後替換', async () => {
    let resolve5: (v: unknown) => void = () => {}
    setup({
      expenses: (q) => (q.get('from') === '2026-11-05' ? new Promise((r) => (resolve5 = r)) : page([item('day6', '999')])),
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    expect(w.text()).toContain('店day6')
    expect(w.text()).not.toContain('載入中')
    expect(w.get('.list').classes()).toContain('stale')
    expect(w.get('.list').attributes('aria-busy')).toBe('true')
    resolve5(page([item('day5', '50')]))
    await flushPromises()
    expect(w.text()).toContain('店day5')
    expect(w.text()).not.toContain('店day6')
    expect(w.get('.list').classes()).not.toContain('stale')
    expect(w.get('.list').attributes('aria-busy')).toBe('false')
  })

  it('從「沒有支出」切換：淡化保留「沒有支出」，不顯示「載入中」', async () => {
    setup({
      expenses: (q) => (q.get('from') === '2026-11-05' ? new Promise(() => {}) : page([])),
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(w.text()).toContain('沒有支出')
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    expect(w.text()).toContain('沒有支出')
    expect(w.text()).not.toContain('載入中')
    expect(w.get('.list').classes()).toContain('stale')
  })

  it('淡化期間連點兩次：一直淡化保留原明細，最後只顯示最後一次', async () => {
    const pending: Record<string, (v: unknown) => void> = {}
    setup({
      expenses: (q) => (q.get('from') === '2026-11-06' ? page([item('day6', '999')]) : new Promise((r) => (pending[q.get('from')!] = r))),
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await w.findAll('.hit')[2].trigger('click')
    await flushPromises()
    pending['2026-11-05'](page([item('day5', '50')]))
    await flushPromises()
    expect(w.text()).toContain('店day6')
    expect(w.text()).not.toContain('店day5')
    expect(w.get('.list').classes()).toContain('stale')
    pending['2026-11-03'](page([item('day3', '30')]))
    await flushPromises()
    expect(w.text()).toContain('店day3')
    expect(w.text()).not.toContain('店day6')
    expect(w.get('.list').classes()).not.toContain('stale')
  })

  it('淡化期間換儲存格：清掉淡化，新儲存格第一次載入顯示「載入中」', async () => {
    setup({
      expenses: (q) => (q.get('from') === '2026-11-06' ? page([item('day6', '999')]) : new Promise(() => {})),
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    await w.setProps({ target: yearTarget })
    await flushPromises()
    expect(w.text()).not.toContain('店day6')
    expect(w.get('.list').classes()).not.toContain('stale')
    expect(w.text()).toContain('載入中')
  })

  it('切換選取後新明細失敗：移除舊明細，顯示重試', async () => {
    setup({
      expenses: (q) => {
        if (q.get('from') === '2026-11-05') throw new Error('x')
        return page([item('day6', '999')])
      },
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    expect(w.text()).not.toContain('店day6')
    expect(w.text()).toContain('載入失敗')
    expect(w.get('.list').classes()).not.toContain('stale')
  })

  it('選取的期間沒有支出', async () => {
    setup({ expenses: () => page([]) })
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(w.text()).toContain('沒有支出')
  })

  it('捲到底（哨兵進入畫面）載入下一頁；外幣顯示原幣；沒有下一頁不再請求', async () => {
    setup({
      expenses: (q) => (q.get('before') === 'x' ? page([item('2', '5', 'USD')]) : page([item('1', '300')], 'x')),
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    expect(ioCallback).not.toBeNull()
    ioCallback!([{ isIntersecting: true }])
    ioCallback!([{ isIntersecting: true }])
    await flushPromises()
    expect(expenseCalls()).toHaveLength(2)
    expect(expenseCalls()[1].get('before')).toBe('x')
    expect(w.text()).toContain('店1')
    expect(w.text()).toContain('US$5')
    ioCallback!([{ isIntersecting: true }])
    await flushPromises()
    expect(expenseCalls()).toHaveLength(2)
  })

  it('下一頁載入失敗後不自動重送，只能按重試', async () => {
    let failPage2 = true
    setup({
      expenses: (q) => {
        if (q.get('before') === 'x') {
          if (failPage2) throw new Error('offline')
          return page([item('2', '20')])
        }
        return page([item('1', '300')], 'x')
      },
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    ioCallback!([{ isIntersecting: true }])
    await flushPromises()
    expect(expenseCalls()).toHaveLength(2)
    ioCallback!([{ isIntersecting: true }])
    await flushPromises()
    expect(expenseCalls()).toHaveLength(2)
    failPage2 = false
    await btn(w, '重試')!.trigger('click')
    await flushPromises()
    expect(expenseCalls()).toHaveLength(3)
    expect(w.text()).toContain('店2')
  })
})

describe('CellPanel 前往與只有明細的面板', () => {
  it('月格前往「日曆 ›」：送出 view 並關閉', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    await btn(w, '日曆 ›')!.trigger('click')
    expect(w.emitted('view')![0]).toEqual([monthTarget.view])
    expect(w.emitted('close')).toBeTruthy()
  })

  it('年格前往「2025 各月 ›」', async () => {
    setup()
    const w = mountPanel(yearTarget)
    await flushPromises()
    await btn(w, '2025 各月 ›')!.trigger('click')
    expect(w.emitted('view')![0]).toEqual([yearTarget.view])
  })

  it('日檢視開啟：只有明細，沒有長條圖、焦點列、切換列與前往', async () => {
    setup()
    const w = mountPanel({ ...monthTarget, bars: null, view: null })
    await flushPromises()
    expect(w.find('.chart').exists()).toBe(false)
    expect(w.find('.focus').exists()).toBe(false)
    expect(btn(w, '整月')).toBeUndefined()
    expect(w.text()).not.toContain('›')
    expect(expenseCalls()).toHaveLength(1)
    expect(lastRange()).toEqual(['2026-11-01', '2026-11-30'])
  })
})

describe('CellPanel 快取', () => {
  const pivotCalls = () => apiMock.mock.calls.filter((c) => c[1] === '/v1/reports/pivot')

  it('重新開啟同一儲存格：長條與明細第一頁立即顯示，同一面板實例不再發請求', async () => {
    setup()
    const w = mountPanel(monthTarget)
    await flushPromises()
    await w.setProps({ target: null })
    await w.setProps({ target: monthTarget })
    expect(w.find('.skeleton').exists()).toBe(false)
    expect(pressed(w)[5]).toBe('true')
    expect(w.text()).toContain('店1')
    expect(w.text()).not.toContain('載入中')
    expect(w.get('.list').classes()).not.toContain('stale')
    await flushPromises()
    expect(pivotCalls()).toHaveLength(1)
    expect(expenseCalls()).toHaveLength(1)
  })

  it('長條有快取、明細沒有：長條立即顯示，明細照常顯示「載入中」', async () => {
    setup({ expenses: () => new Promise(() => {}) })
    await queryPivot({ from: monthTarget.from, to: monthTarget.to, rows: [], cols: ['day'], category_ids: ['c1'] })
    const w = mountPanel(monthTarget)
    expect(w.find('.skeleton').exists()).toBe(false)
    expect(pressed(w)[5]).toBe('true')
    await flushPromises()
    expect(w.text()).toContain('載入中')
  })

  it('切回查過的長條或整段：明細立即顯示，不淡化、不發請求', async () => {
    setup({
      expenses: (q) =>
        q.get('from') === '2026-11-05' ? page([item('day5', '50')]) : q.get('from') === '2026-11-06' ? page([item('day6', '999')]) : page([item('m', '1')]),
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    await btn(w, '整月')!.trigger('click')
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    expect(expenseCalls()).toHaveLength(3)
    await w.findAll('.hit')[5].trigger('click')
    expect(w.text()).toContain('店day6')
    expect(w.get('.list').classes()).not.toContain('stale')
    await btn(w, '整月')!.trigger('click')
    expect(w.text()).toContain('店m')
    expect(w.get('.list').classes()).not.toContain('stale')
    await flushPromises()
    expect(expenseCalls()).toHaveLength(3)
  })

  it('已接上第二頁時第一頁背景更新回來：不替換，項目不重複', async () => {
    setup({ expenses: () => page([item('1', '300')], 'x') })
    mountPanel(monthTarget).unmount()
    await flushPromises()
    let resolveFirst!: (v: unknown) => void
    setup({
      expenses: (q) => (q.get('before') === 'x' ? page([item('2', '20')]) : new Promise((r) => (resolveFirst = r))),
    })
    const w = mountPanel(monthTarget)
    expect(w.text()).toContain('店1')
    await flushPromises()
    ioCallback!([{ isIntersecting: true }])
    await flushPromises()
    expect(w.text()).toContain('店2')
    resolveFirst(page([item('1', '300'), item('2', '20')], 'y'))
    await flushPromises()
    expect(w.findAll('.row')).toHaveLength(2)
    expect(w.text()).toContain('店1')
    expect(w.text()).toContain('店2')
  })

  it('只有第一頁時背景更新回來：替換為新內容與新的 next', async () => {
    setup({ expenses: () => page([item('1', '300')], 'x') })
    mountPanel(monthTarget).unmount()
    await flushPromises()
    setup({ expenses: (q) => (q.get('before') === 'y' ? page([item('8', '8')]) : page([item('9', '9')], 'y')) })
    const w = mountPanel(monthTarget)
    expect(w.text()).toContain('店1')
    await flushPromises()
    expect(w.text()).toContain('店9')
    expect(w.text()).not.toContain('店1')
    ioCallback!([{ isIntersecting: true }])
    await flushPromises()
    expect(expenseCalls().at(-1)!.get('before')).toBe('y')
    expect(w.text()).toContain('店8')
  })

  it('長條背景更新回來：數值更新，選取不變', async () => {
    setup()
    mountPanel(monthTarget).unmount()
    await flushPromises()
    setup({
      pivot: () =>
        pivotOf([
          { row: [], col: ['2026-11-05'], value: '400' },
          { row: [], col: ['2026-11-06'], value: '1500' },
          { row: [], col: ['2026-11-07'], value: '5000' },
        ]),
    })
    const w = mountPanel(monthTarget)
    expect(pressed(w)[5]).toBe('true')
    await flushPromises()
    expect(pressed(w)[5]).toBe('true')
    expect(pressed(w)[6]).toBe('false')
    expect(focus(w)).toContain(formatMoney('1500'))
  })
})

describe('CellPanel 快取審查修正', () => {
  it('第二頁載入中時第一頁背景更新回來：不替換，項目不重複', async () => {
    setup({ expenses: () => page([item('1', '300')], 'x') })
    mountPanel(monthTarget).unmount()
    await flushPromises()
    let resolveFirst!: (v: unknown) => void
    let resolveSecond!: (v: unknown) => void
    setup({
      expenses: (q) =>
        q.get('before') === 'x' ? new Promise((r) => (resolveSecond = r)) : new Promise((r) => (resolveFirst = r)),
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    ioCallback!([{ isIntersecting: true }])
    await flushPromises()
    resolveFirst(page([item('0', '900'), item('1', '300')], 'y'))
    await flushPromises()
    resolveSecond(page([item('2', '20')]))
    await flushPromises()
    expect(w.findAll('.row').map((r) => r.find('.merchant').text())).toEqual(['店1', '店2'])
  })
})

describe('CellPanel 快取審查修正：快速關閉再開啟', () => {
  it('長條：先前發出的背景更新回來仍更新數值', async () => {
    setup()
    mountPanel(monthTarget).unmount()
    await flushPromises()
    let resolveBars!: (v: unknown) => void
    setup({ pivot: () => new Promise((r) => (resolveBars = r)) })
    const w = mountPanel(monthTarget)
    await w.setProps({ target: null })
    await w.setProps({ target: monthTarget })
    resolveBars(pivotOf([
      { row: [], col: ['2026-11-05'], value: '400' },
      { row: [], col: ['2026-11-06'], value: '1500' },
    ]))
    await flushPromises()
    expect(focus(w)).toContain(formatMoney('1500'))
  })

  it('明細：先前發出的第一頁背景更新回來仍替換', async () => {
    setup()
    mountPanel(monthTarget).unmount()
    await flushPromises()
    let resolveFirst!: (v: unknown) => void
    setup({ expenses: () => new Promise((r) => (resolveFirst = r)) })
    const w = mountPanel(monthTarget)
    await w.setProps({ target: null })
    await w.setProps({ target: monthTarget })
    expect(w.text()).toContain('店1')
    resolveFirst(page([item('9', '9')]))
    await flushPromises()
    expect(w.text()).toContain('店9')
  })
})

describe('CellPanel 快取複審修正', () => {
  it('切到新期間載入失敗後，舊期間的背景更新回來不填回畫面', async () => {
    setup()
    mountPanel(monthTarget).unmount()
    await flushPromises()
    let resolveOld!: (v: unknown) => void
    setup({
      expenses: (q) => {
        if (q.get('from') === '2026-11-05') throw new Error('boom')
        return new Promise((r) => (resolveOld = r))
      },
    })
    const w = mountPanel(monthTarget)
    await flushPromises()
    await w.findAll('.hit')[4].trigger('click')
    await flushPromises()
    expect(w.text()).toContain('載入失敗')
    resolveOld(page([item('old', '1')]))
    await flushPromises()
    expect(w.text()).not.toContain('店old')
    expect(w.findAll('.row')).toHaveLength(0)
  })
})
