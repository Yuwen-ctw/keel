import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import { createMemoryHistory, createRouter } from 'vue-router'
import OverviewView from './OverviewView.vue'
import { ApiError } from '../lib/api'

const router = createRouter({
  history: createMemoryHistory(),
  routes: [
    { path: '/budgets/:id', component: { template: '<i/>' } },
    { path: '/:p(.*)*', component: { template: '<i/>' } },
  ],
})
const mountView = () => mount(OverviewView, { global: { plugins: [router] } })

const netWorth = (over: Record<string, unknown> = {}) => ({
  as_of: '2026-11-19',
  assets: [],
  liabilities: [],
  total_assets: '407800',
  total_liabilities: '215000',
  net_worth: '192800',
  incomplete: false,
  missing: [],
  fx: null,
  excluded: { draft_count: 0 },
  ...over,
})

const basket = {
  account_id: 'b1',
  name: '美股籃',
  currency: 'USD',
  mode: 'holdings',
  holdings: [
    { instrument_id: 'i1', symbol: 'VT', market: 'US', asset_class: 'equity', quantity: '10', price: null, price_date: '', market_value: null },
  ],
  cash: null,
  cash_date: '',
  total_value: null,
  inflow: '0',
  outflow: '0',
  return_rate: null,
  xirr: null,
  dividend_return: null,
  price_return: null,
  missing_prices: ['VT'],
}

type Obj = Record<string, unknown>
function setup(o: { unalloc?: Obj; seriesFail?: boolean; nw?: Obj; summary?: Obj; budgets?: Obj; series?: Obj } = {}) {
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/v1/reports/net-worth/series')) {
      if (o.seriesFail) throw new ApiError(500, 'internal', 'x')
      return {
        points: [
          { date: '2026-01-01', net_worth: '100000', incomplete: false },
          { date: '2026-06-01', net_worth: '150000', incomplete: false },
          { date: '2026-11-19', net_worth: '192800', incomplete: false },
        ],
        snapshot_boundary: '',
        excluded: { draft_count: 0 },
        ...o.series,
      }
    }
    if (path.startsWith('/v1/reports/net-worth')) return netWorth(o.nw)
    if (path.startsWith('/v1/reports/unallocated'))
      return {
        as_of: '2026-11-19', cash_twd: '10000', credit_card_twd: '1200', budget_total: '0', amount: '8800',
        accounts: [
          { account_id: 'a', name: '活存', type: 'cash', currency: 'TWD', amount: '10000', amount_twd: '10000', as_of_date: '2026-11-01' },
          { account_id: 'c', name: '信用卡', type: 'credit_card', currency: 'TWD', amount: '1200', amount_twd: '1200', as_of_date: '2026-11-12' },
        ],
        incomplete: false,
        excluded: { draft_count: 0 },
        ...o.unalloc,
      }
    if (path.startsWith('/v1/investments/summary'))
      return {
        as_of: '2026-11-19',
        baskets: [{ ...basket, total_value: '24000', return_rate: '0.1692', xirr: '0.214', missing_prices: [],
          holdings: [{ ...basket.holdings[0], price: '100', price_date: '2026-11-18', market_value: '1000' }] }],
        total_value_twd: '24000', fx: { value: '32', date: '2026-11-18' },
        equity_ratio: '0.94', bond_ratio: '0.06', incomplete: false, missing_prices: [], missing_fx: false,
        excluded: { draft_count: 0 },
        ...o.summary,
      }
    if (path.startsWith('/v1/reports/budgets'))
      return {
        as_of: '2026-11-19',
        budgets: [
          { budget_id: 'x', name: '生活伙食', balance: '27365', month_in: '5000', month_out: '3200' },
          { budget_id: 'y', name: '娛樂學習', balance: '-1200', month_in: '0', month_out: '1200' },
        ],
        excluded: { draft_count: 0, draft_amount: '0' },
        ...o.budgets,
      }
    throw new Error('unexpected ' + path)
  })
}

describe('OverviewView', () => {
  beforeEach(() => {
    apiMock.mockReset()
  })

  it('顯示淨值、未分配、報酬率與超支', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    const t = w.text()
    expect(t).toContain('192,800')
    expect(t).toContain('8,800')
    expect(t).toContain('16.92%')
    expect(t).toContain('超支')
    expect(t).toContain('11/01')
    expect(w.find('svg[role="img"]').exists()).toBe(true)
  })

  it('incomplete：顯示缺漏提示，籃子缺價格', async () => {
    setup({
      nw: { incomplete: true, missing: ['VT', 'USDTWD'], net_worth: '5000', total_assets: '6000', total_liabilities: '1000' },
      unalloc: { incomplete: true, amount: '700' },
      summary: { baskets: [basket], total_value_twd: null, incomplete: true, missing_prices: ['VT'], equity_ratio: null, bond_ratio: null },
    })
    const w = mountView()
    await flushPromises()
    const t = w.text()
    expect(t).toContain('資料不完整：缺 VT、美元匯率')
    expect(w.get('[data-testid="nw-headline"]').text()).toBe('5,000')
    expect(w.get('[data-testid="un-amount"]').text()).toBe('700')
    expect(t).toContain('不含缺漏項目')
    expect(t).toContain('—')
    expect(w.get('[data-testid="inv-detail"]').attributes('href')).toBe('/investments')
  })

  it('draft_count > 0 顯示草稿未計入', async () => {
    setup({ budgets: { excluded: { draft_count: 3, draft_amount: '300' } } })
    const w = mountView()
    await flushPromises()
    expect(w.text()).toContain('另有 3 筆草稿未計入')
  })

  it('載入中顯示「載入中…」，沒有空的走勢區', async () => {
    apiMock.mockImplementation(() => new Promise(() => {}))
    const w = mountView()
    await flushPromises()
    expect(w.text()).toContain('載入中…')
    expect(w.find('svg').exists()).toBe(false)
  })

  it('走勢載入失敗：顯示錯誤與 44px 重試，點擊會重送', async () => {
    setup({ seriesFail: true })
    const w = mountView()
    await flushPromises()
    const err = w.get('[data-testid="series-error"]')
    expect(err.text()).toContain('走勢載入失敗')
    const before = apiMock.mock.calls.length
    const btn = err.get('button')
    expect(btn.classes()).toContain('tap')
    await btn.trigger('click')
    expect(apiMock.mock.calls.length).toBe(before + 1)
  })

  const pt = (date: string, net_worth: string, source: string, incomplete = false) => ({ date, net_worth, incomplete, source })

  it('snapshot_boundary 在範圍內：顯示分界標記與說明', async () => {
    setup({
      series: {
        snapshot_boundary: '2026-06-01',
        points: [pt('2026-01-01', '100000', 'snapshot'), pt('2026-06-01', '150000', 'snapshot'), pt('2026-11-19', '192800', 'computed')],
      },
    })
    const w = mountView()
    await flushPromises()
    expect(w.get('[data-testid="nw-boundary"]').text()).toContain('此前為 Excel 月底數字')
  })

  it('snapshot_boundary 為空字串或早於範圍起點：不顯示標記', async () => {
    setup()
    let w = mountView()
    await flushPromises()
    expect(w.find('[data-testid="nw-boundary"]').exists()).toBe(false)
    setup({ series: { snapshot_boundary: '2025-12-31' } })
    w = mountView()
    await flushPromises()
    expect(w.find('[data-testid="nw-boundary"]').exists()).toBe(false)
  })

  it('快照點仍畫進走勢線，incomplete 的點照舊過濾', async () => {
    setup({
      series: {
        snapshot_boundary: '2026-06-01',
        points: [
          pt('2026-01-01', '100000', 'snapshot'),
          pt('2026-03-01', '1', 'snapshot', true),
          pt('2026-06-01', '150000', 'snapshot'),
          pt('2026-11-19', '192800', 'computed'),
        ],
      },
    })
    const w = mountView()
    await flushPromises()
    const svg = w.get('svg[role="img"]')
    const total = svg.findAll('polyline').reduce((n, l) => n + l.attributes('points')!.trim().split(/\s+/).length, 0)
    // 3 個有效點；分界點同時屬於快照段與計算段，故折線座標共 4 組
    expect(total).toBe(4)
    expect(svg.attributes('aria-label')).toContain('2026-01-01')
  })

  it('快照路徑 incomplete：顯示「使用較早的月底快照」，不出現空的「缺 」', async () => {
    setup({ nw: { source: 'snapshot', incomplete: true, missing: [], snapshot: { date: '2026-10-31' } } })
    const w = mountView()
    await flushPromises()
    expect(w.text()).toContain('使用較早的月底快照')
    expect(w.text()).not.toContain('資料不完整：缺')
  })
  it('預算列：剩餘、本月撥入花費、超支，點擊進入明細頁', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    const t = w.text()
    expect(t).toContain('剩 27,365')
    expect(t).toContain('本月 撥入 5,000 · 花費 3,200')
    expect(t).toContain('超支 1,200')
    expect(t).not.toContain('−1,200')
    await router.push('/overview')
    await w.findAll('a').find((a) => a.text().includes('生活伙食'))!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/budgets/x')
    expect(apiMock).toHaveBeenCalledWith('GET', expect.stringMatching(/^\/v1\/reports\/budgets\?as_of=.*&month=\d{4}-\d{2}$/))
  })

  it('「怎麼算」展開後顯示公式', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    expect(w.find('[data-testid="un-how"]').exists()).toBe(false)
    await w.findAll('button').find((b) => b.text() === '怎麼算')!.trigger('click')
    const how = w.get('[data-testid="un-how"]').text().replace(/\s+/g, ' ')
    expect(how).toContain('現金帳戶合計 10,000 − 信用卡未繳 1,200 − 預算餘額合計 0 = 未分配 8,800')
    expect(how).toContain('還沒被分到任何預算的錢')
  })
  const seriesCalls = () => apiMock.mock.calls.map((c) => c[1] as string).filter((p) => p.startsWith('/v1/reports/net-worth/series'))
  const chip = (w: ReturnType<typeof mountView>, label: string) => w.findAll('button').find((b) => b.text() === label)!

  it('走勢區間：預設近一年 month；切換帶對應 interval 與 from', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    const today = new Date(Date.now() + 8 * 3600e3).toISOString().slice(0, 10)
    expect(seriesCalls()).toHaveLength(1)
    expect(seriesCalls()[0]).toMatch(/interval=month$/)
    expect(chip(w, '近一年').attributes('aria-pressed')).toBe('true')

    await chip(w, '近一月').trigger('click')
    await flushPromises()
    let q = new URLSearchParams(seriesCalls().at(-1)!.split('?')[1])
    expect(q.get('interval')).toBe('day')
    expect((Date.parse(q.get('to')!) - Date.parse(q.get('from')!)) / 86400e3).toBe(29)
    expect(q.get('to')).toBe(today)

    await chip(w, '近三月').trigger('click')
    await flushPromises()
    q = new URLSearchParams(seriesCalls().at(-1)!.split('?')[1])
    expect(q.get('interval')).toBe('week')

    await chip(w, '近三年').trigger('click')
    await flushPromises()
    q = new URLSearchParams(seriesCalls().at(-1)!.split('?')[1])
    expect(q.get('interval')).toBe('month')
    expect(Number(q.get('to')!.slice(0, 4)) - Number(q.get('from')!.slice(0, 4))).toBe(3)

    await chip(w, '全部').trigger('click')
    await flushPromises()
    q = new URLSearchParams(seriesCalls().at(-1)!.split('?')[1])
    expect(q.get('interval')).toBe('month')
    expect(q.get('from')).toBe('2000-01-01')
    expect(chip(w, '全部').attributes('aria-pressed')).toBe('true')
  })

  it('全部：沒有快照時只取一年內的點；有快照時略過開頭 incomplete 的 0', async () => {
    const old = (d: string) => ({ date: d, net_worth: '0', incomplete: true, source: 'computed' })
    setup({ series: { snapshot_boundary: '', points: [old('2010-01-01'), pt('2026-01-01', '1', 'computed'), pt('2026-11-19', '2', 'computed')] } })
    let w = mountView()
    await flushPromises()
    await chip(w, '全部').trigger('click')
    await flushPromises()
    expect(w.get('[data-testid="x-start"]').text()).not.toContain('2010')

    setup({ series: { snapshot_boundary: '2026-06-01', points: [old('2010-01-01'), pt('2025-12-31', '100', 'snapshot'), pt('2026-11-19', '200', 'computed')] } })
    w = mountView()
    await flushPromises()
    await chip(w, '全部').trigger('click')
    await flushPromises()
    expect(w.get('[data-testid="x-start"]').text()).toBe('2025/12/31')
  })

  it('快速切換區間：舊回應晚到時被丟棄，載入中顯示狀態', async () => {
    const pending: Record<string, (v: unknown) => void> = {}
    apiMock.mockImplementation((_m: string, path: string) => {
      if (path.startsWith('/v1/reports/net-worth/series'))
        return new Promise((r) => { pending[path.match(/interval=([a-z]+)/)![1]] = r })
      return new Promise(() => {})
    })
    const w = mountView()
    await flushPromises()
    await chip(w, '近一月').trigger('click')
    await chip(w, '近三月').trigger('click')
    expect(w.find('[data-testid="series-loading"]').exists()).toBe(true)
    const body = (v: string) => ({ points: [pt('2026-01-01', v, 'computed'), pt('2026-11-19', v, 'computed')], snapshot_boundary: '', excluded: { draft_count: 0 } })
    pending.week(body('222'))
    await flushPromises()
    pending.day(body('111'))
    await flushPromises()
    expect(w.get('[data-testid="y-max"]').text()).toBe('222')
  })
})
