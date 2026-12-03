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
import { resetCatalog } from '../lib/catalog'

const router = createRouter({
  history: createMemoryHistory(),
  routes: [
    { path: '/budgets/:id', component: { template: '<i/>' } },
    { path: '/accounts/:id', component: { template: '<i/>' } },
    { path: '/:p(.*)*', component: { template: '<i/>' } },
  ],
})
const mountView = () => mount(OverviewView, { global: { plugins: [router] } })

const live = (over: Record<string, unknown> = {}) => ({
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
  source: 'live',
  ...over,
})
const netWorth = (over: Record<string, unknown> = {}) => ({
  as_of: '2026-11-19',
  available: true,
  source: 'live',
  net_worth: '192800',
  incomplete: false,
  valuation_start: '2026-10-31',
  excluded: { draft_count: 0 },
  live: live(),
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
function setup(o: { unalloc?: Obj; seriesFail?: boolean; nw?: Obj; summary?: Obj; budgets?: Obj; series?: Obj; accounts?: Obj[] } = {}) {
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path === '/v1/accounts') return { items: o.accounts ?? [] }
    if (path.startsWith('/v1/reports/net-worth/series')) {
      if (o.seriesFail) throw new ApiError(500, 'internal', 'x')
      return {
        points: [
          { date: '2026-01-01', net_worth: '100000', incomplete: false },
          { date: '2026-06-01', net_worth: '150000', incomplete: false },
          { date: '2026-11-19', net_worth: '192800', incomplete: false },
        ],
        excluded: { draft_count: 0 },
        ...o.series,
      }
    }
    if (path.startsWith('/v1/reports/net-worth')) return netWorth(o.nw)
    if (path.startsWith('/v1/reports/unallocated'))
      return {
        as_of: '2026-11-19',
        by_currency: [{ currency: 'TWD', cash: '10000', credit_card: '1200', budget_total: '0', amount: '8800' }],
        total_twd: '8800', fx: null,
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
        excluded: { draft_count: 0, draft_amounts: [] },
        ...o.budgets,
      }
    throw new Error('unexpected ' + path)
  })
}

describe('OverviewView', () => {
  beforeEach(() => {
    resetCatalog()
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

  it('投資卡只顯示股票比重，不並列債券比重', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    expect(w.get('[data-testid="equity-ratio"]').text()).toBe('94%')
    expect(w.text()).toContain('股票比重')
    expect(w.text()).not.toContain('股債比')
    expect(w.text()).not.toContain('6%')
  })

  it('股票比重沒有資料時顯示「—」', async () => {
    setup({ summary: { equity_ratio: null, bond_ratio: null } })
    const w = mountView()
    await flushPromises()
    expect(w.get('[data-testid="equity-ratio"]').text()).toBe('—')
  })

  it('未分配每個幣別一列，台幣在前，下方顯示台幣約當合計與匯率日期', async () => {
    setup({
      unalloc: {
        by_currency: [
          { currency: 'TWD', cash: '40000', credit_card: '5000', budget_total: '0', amount: '35000' },
          { currency: 'USD', cash: '600', credit_card: '0', budget_total: '100', amount: '500' },
        ],
        total_twd: '51000',
        fx: { value: '32', date: '2026-11-27', source: 'manual' },
      },
    })
    const w = mountView()
    await flushPromises()
    const rows = w.findAll('[data-testid="un-amount"]').map((x) => x.text())
    expect(rows).toEqual(['35,000', 'US$500'])
    expect(w.get('[data-testid="un-total"]').text()).toContain('51,000')
    expect(w.get('[data-testid="un-total"]').text()).toContain('2026-11-27')
    await w.findAll('button').find((b) => b.text() === '計算方式')!.trigger('click')
    expect(w.get('[data-testid="un-how"]').text()).toContain('US$600')
  })

  it('只有台幣時不顯示台幣約當合計列', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    expect(w.find('[data-testid="un-total"]').exists()).toBe(false)
  })

  it('只有美元時也顯示台幣約當合計', async () => {
    setup({
      unalloc: {
        by_currency: [{ currency: 'USD', cash: '600', credit_card: '0', budget_total: '100', amount: '500' }],
        total_twd: '16000',
        fx: { value: '32', date: '2026-11-27', source: 'manual' },
      },
    })
    const w = mountView()
    await flushPromises()
    expect(w.get('[data-testid="un-total"]').text()).toContain('16,000')
  })

  it('有帳戶沒有餘額時顯示「部分帳戶無餘額」', async () => {
    setup({
      unalloc: {
        by_currency: [
          { currency: 'TWD', cash: '10000', credit_card: '0', budget_total: '0', amount: '10000' },
          { currency: 'USD', cash: '0', credit_card: '0', budget_total: '0', amount: '0' },
        ],
        accounts: [
          { account_id: 'a', name: '活存', type: 'cash', currency: 'TWD', amount: '10000', amount_twd: '10000', as_of_date: '2026-11-01' },
          { account_id: 'u', name: '美元活存', type: 'cash', currency: 'USD', amount: null, amount_twd: null, as_of_date: '' },
        ],
        incomplete: true,
      },
    })
    const w = mountView()
    await flushPromises()
    expect(w.text()).toContain('部分帳戶無餘額')
    expect(w.text()).not.toContain('資料不完整不含缺漏項目')
  })

  it('同時有無餘額帳戶與缺匯率：兩個提示都顯示，不顯示資料不完整', async () => {
    setup({
      unalloc: {
        by_currency: [
          { currency: 'TWD', cash: '10000', credit_card: '0', budget_total: '0', amount: '10000' },
          { currency: 'USD', cash: '600', credit_card: '0', budget_total: '0', amount: '600' },
        ],
        accounts: [
          { account_id: 'a', name: '活存', type: 'cash', currency: 'TWD', amount: null, amount_twd: null, as_of_date: '' },
        ],
        incomplete: true,
        missing_fx: true,
      },
    })
    const w = mountView()
    await flushPromises()
    expect(w.text()).toContain('部分帳戶無餘額')
    expect(w.text()).toContain('缺少匯率，部分外幣未換算')
    expect(w.text()).not.toContain('資料不完整')
  })

  it('只有缺匯率：只顯示缺匯率提示', async () => {
    setup({
      unalloc: {
        by_currency: [{ currency: 'USD', cash: '600', credit_card: '0', budget_total: '0', amount: '600' }],
        incomplete: true,
        missing_fx: true,
      },
    })
    const w = mountView()
    await flushPromises()
    expect(w.text()).toContain('缺少匯率，部分外幣未換算')
    expect(w.text()).not.toContain('部分帳戶無餘額')
    expect(w.text()).not.toContain('資料不完整')
  })

  it('帳戶都有餘額但資料不完整（缺匯率）時顯示原本的提示', async () => {
    setup({
      unalloc: {
        by_currency: [
          { currency: 'TWD', cash: '10000', credit_card: '0', budget_total: '0', amount: '10000' },
          { currency: 'USD', cash: '600', credit_card: '0', budget_total: '0', amount: '600' },
        ],
        incomplete: true,
      },
    })
    const w = mountView()
    await flushPromises()
    expect(w.text()).toContain('資料不完整')
    expect(w.text()).not.toContain('部分帳戶無餘額')
  })

  it('預算列表的美元預算以 US$ 顯示', async () => {
    setup({
      budgets: {
        budgets: [{ budget_id: 'u', name: '旅遊', currency: 'USD', balance: '500', month_in: '100', month_out: '12.5' }],
      },
    })
    const w = mountView()
    await flushPromises()
    const t = w.text()
    expect(t).toContain('餘額 US$500')
    expect(t).toContain('本月支出 US$12.50')
  })

  it('incomplete：顯示缺漏提示，籃子缺價格', async () => {
    setup({
      nw: { incomplete: true, net_worth: '5000', live: live({ incomplete: true, missing: ['VT', 'USDTWD'], net_worth: '5000', total_assets: '6000', total_liabilities: '1000' }) },
      unalloc: { incomplete: true, by_currency: [{ currency: 'TWD', cash: '10000', credit_card: '1200', budget_total: '8100', amount: '700' }] },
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
    setup({ budgets: { excluded: { draft_count: 3, draft_amounts: [{ currency: 'TWD', amount: '300' }] } } })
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

  it('有 Excel 匯入的點：畫虛線，但不顯示虛線說明文字', async () => {
    setup({ series: { points: [pt('2026-01-01', '100000', 'import'), pt('2026-06-01', '150000', 'import'), pt('2026-11-19', '192800', 'live')] } })
    const w = mountView()
    await flushPromises()
    expect(w.find('[data-testid="line-import"]').exists()).toBe(true)
    expect(w.find('[data-testid="nw-import-note"]').exists()).toBe(false)
    expect(w.text()).not.toContain('虛線為')
  })

  it('快照點仍畫進走勢線，incomplete 的點照舊過濾', async () => {
    setup({
      series: {
        points: [
          pt('2026-01-01', '100000', 'import'),
          pt('2026-03-01', '1', 'import', true),
          pt('2026-06-01', '150000', 'import'),
          pt('2026-11-19', '192800', 'live'),
        ],
      },
    })
    const w = mountView()
    await flushPromises()
    const svg = w.get('svg[role="img"]')
    const total = svg.findAll('polyline').reduce((n, l) => n + l.attributes('points')!.trim().split(/\s+/).length, 0)
    // 3 個有效點；06-01 同時屬於虛線段與實線段，故折線座標共 4 組
    expect(total).toBe(4)
    expect(svg.attributes('aria-label')).toContain('2026-01-01')
  })

  it('淨值讀的是 Excel 匯入快照：顯示數字與來源，不顯示資料不完整與資產負債', async () => {
    setup({ nw: { source: 'import', net_worth: '9402759', live: undefined, snapshot: { date: '2026-10-31', source: 'import', net_worth: '9402759', items: [] } } })
    const w = mountView()
    await flushPromises()
    expect(w.get('[data-testid="nw-headline"]').text()).toBe('9,402,759')
    expect(w.text()).toContain('Excel 匯入')
    expect(w.text()).not.toContain('資料不完整')
    expect(w.text()).not.toContain('資產 ')
  })

  it('這天沒有淨值資料：顯示說明', async () => {
    setup({ nw: { available: false, source: '', net_worth: '0', live: undefined } })
    const w = mountView()
    await flushPromises()
    expect(w.text()).toContain('這天沒有淨值資料')
    expect(w.find('[data-testid="nw-headline"]').exists()).toBe(false)
  })

  const line = (name: string, type: string, currency: string, amount: string | null, amount_twd: string | null, as_of_date = '2026-11-24') =>
    ({ account_id: name, name, type, currency, amount, amount_twd, as_of_date })

  it('點「看組成」：依類型列出帳戶、小計與更新日，美金帳戶同時顯示美金與台幣', async () => {
    setup({
      nw: {
        live: live({
          assets: [
            line('Richart', 'cash', 'TWD', '306088', '306088'),
            line('Richart(美金)', 'cash', 'USD', '2400', '78794.4024'),
            line('投資型保單', 'valued_asset', 'TWD', '292520', '292520', '2026-11-01'),
          ],
          liabilities: [line('台新信貸', 'loan', 'TWD', '1259231', '1259231')],
        }),
      },
    })
    const w = mountView()
    await flushPromises()
    expect(w.find('[data-testid="nw-parts"]').exists()).toBe(false)
    await w.get('[data-testid="nw-parts-toggle"]').trigger('click')
    const t = w.get('[data-testid="nw-parts"]').text()
    for (const want of ['現金存款', '384,882', 'Richart(美金)', 'US$2,400', '78,794', '估值資產', '投資型保單', '292,520', '11/01', '貸款', '台新信貸', '1,259,231']) {
      expect(t).toContain(want)
    }
  })

  it('帳戶列連到明細頁，持股模式證券帳戶不連結', async () => {
    const acct = (id: string, type: string, basket_mode: string | null = null) => ({ id, name: id, type, currency: 'TWD', status: 'active', basket_mode })
    setup({
      accounts: [acct('cash1', 'cash'), acct('acctbk', 'brokerage', 'account'), acct('holdbk', 'brokerage', 'holdings'), acct('a', 'cash')],
      nw: {
        live: live({
          assets: [
            line('cash1', 'cash', 'TWD', '100', '100'),
            line('acctbk', 'brokerage', 'TWD', '200', '200'),
            line('holdbk', 'brokerage', 'TWD', '300', '300'),
          ],
        }),
      },
    })
    const w = mountView()
    await flushPromises()
    await w.get('[data-testid="nw-parts-toggle"]').trigger('click')
    const links = w.get('[data-testid="nw-parts"]').findAll('a').map((a) => [a.text(), a.attributes('href')])
    expect(links).toEqual([
      ['cash1', '/accounts/cash1'],
      ['acctbk', '/accounts/acctbk'],
    ])
    expect(w.get('[data-testid="nw-parts"]').text()).toContain('holdbk')
    // 未分配清單的帳戶名稱同樣連到明細頁
    expect(w.findAll('.updates a').map((a) => a.attributes('href'))).toEqual(['/accounts/a'])
  })

  it('組成：缺價格的帳戶顯示「—」並註明', async () => {
    setup({ nw: { incomplete: true, live: live({ incomplete: true, missing: ['VT'], assets: [line('美股證券', 'brokerage', 'USD', null, null, '')] }) } })
    const w = mountView()
    await flushPromises()
    await w.get('[data-testid="nw-parts-toggle"]').trigger('click')
    const t = w.get('[data-testid="nw-parts"]').text()
    expect(t).toContain('美股證券')
    expect(t).toContain('缺價格或匯率')
  })

  it('組成：讀快照的日子列出 Excel 的組成項目', async () => {
    setup({ nw: { source: 'import', net_worth: '900', live: undefined, snapshot: { date: '2026-10-31', source: 'import', net_worth: '900', items: [{ label: '存款', account_id: null, amount_twd: '1000' }, { label: '貸款', account_id: null, amount_twd: '-100' }] } } })
    const w = mountView()
    await flushPromises()
    await w.get('[data-testid="nw-parts-toggle"]').trigger('click')
    const t = w.get('[data-testid="nw-parts"]').text()
    expect(t).toContain('存款')
    expect(t).toContain('1,000')
    expect(t).toContain('−100')
  })

  it('預算列：剩餘、本月撥入花費、超支，點擊進入明細頁', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    const t = w.text()
    expect(t).toContain('餘額 27,365')
    expect(t).toContain('本月撥入 5,000 · 本月支出 3,200')
    expect(t).toContain('超支 1,200')
    expect(t).not.toContain('−1,200')
    await router.push('/overview')
    await w.findAll('a').find((a) => a.text().includes('生活伙食'))!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/budgets/x')
    expect(apiMock).toHaveBeenCalledWith('GET', expect.stringMatching(/^\/v1\/reports\/budgets\?as_of=.*&month=\d{4}-\d{2}$/))
  })

  const howTable = (w: ReturnType<typeof mountView>) => {
    const table = w.get('[data-testid="un-how"] table')
    return {
      head: table.findAll('thead th').map((x) => x.text()),
      rows: table.findAll('tbody tr').map((r) => r.findAll('th, td').map((x) => x.text())),
    }
  }

  it('「計算方式」展開後以表格列出各項，減項為負數，不再有說明句', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    expect(w.find('[data-testid="un-how"]').exists()).toBe(false)
    await w.findAll('button').find((b) => b.text() === '計算方式')!.trigger('click')
    const { head, rows } = howTable(w)
    expect(head).toEqual(['項目', '台幣'])
    expect(rows).toEqual([
      ['現金帳戶餘額', '10,000'],
      ['減：信用卡應付帳款', '−1,200'],
      ['減：預算餘額合計', '0'],
      ['未分配資金', '8,800'],
    ])
    const how = w.get('[data-testid="un-how"]').text()
    expect(how).not.toContain('未分配代表')
    expect(how).not.toContain('尚未分配')
  })

  it('計算方式：台幣與美元各一欄', async () => {
    setup({
      unalloc: {
        by_currency: [
          { currency: 'TWD', cash: '40000', credit_card: '5000', budget_total: '0', amount: '35000' },
          { currency: 'USD', cash: '600', credit_card: '0', budget_total: '100', amount: '500' },
        ],
        total_twd: '51000',
        fx: { value: '32', date: '2026-11-27', source: 'manual' },
      },
    })
    const w = mountView()
    await flushPromises()
    await w.findAll('button').find((b) => b.text() === '計算方式')!.trigger('click')
    const { head, rows } = howTable(w)
    expect(head).toEqual(['項目', '台幣', '美元'])
    expect(rows[0]).toEqual(['現金帳戶餘額', '40,000', 'US$600'])
    expect(rows[2]).toEqual(['減：預算餘額合計', '0', '−US$100'])
    expect(rows[3]).toEqual(['未分配資金', '35,000', 'US$500'])
  })

  it('計算方式：只有美元時只有美元一欄', async () => {
    setup({
      unalloc: {
        by_currency: [{ currency: 'USD', cash: '600', credit_card: '0', budget_total: '100', amount: '500' }],
        total_twd: '16000',
        fx: { value: '32', date: '2026-11-27', source: 'manual' },
      },
    })
    const w = mountView()
    await flushPromises()
    await w.findAll('button').find((b) => b.text() === '計算方式')!.trigger('click')
    expect(howTable(w).head).toEqual(['項目', '美元'])
  })

  it('卡片標題與按鈕使用財務用語', async () => {
    setup()
    const w = mountView()
    await flushPromises()
    const t = w.text()
    expect(t).toContain('未分配資金')
    expect(t).toContain('預算餘額')
    expect(t).not.toContain('未分配的錢')
    expect(t).not.toContain('預算剩餘')
    const toggle = w.get('[data-testid="nw-parts-toggle"]')
    expect(toggle.text()).toBe('資產負債明細')
    await toggle.trigger('click')
    expect(toggle.text()).toBe('收合明細')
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
    expect(q.has('from')).toBe(false)
    expect(q.get('to')).toBe(today)
    expect(chip(w, '全部').attributes('aria-pressed')).toBe('true')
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
    const body = (v: string) => ({ points: [pt('2026-01-01', v, 'computed'), pt('2026-11-19', v, 'computed')], excluded: { draft_count: 0 } })
    pending.week(body('222'))
    await flushPromises()
    pending.day(body('111'))
    await flushPromises()
    expect(w.get('[data-testid="y-max"]').text()).toBe('222')
  })

  it('moduleTab 為 diet 時不呼叫財務總覽 API', async () => {
    const { moduleTab } = await import('../lib/moduleTab')
    apiMock.mockReset()
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/nutrition/summary')) return { period: 'day', from: '', to: '', groups: [], targets: [] }
      if (path.startsWith('/v1/diet/meals')) return { entries: [] }
      if (path.startsWith('/v1/diet/drafts/summary')) return { count: 0, energy: '0' }
      throw new Error('unexpected ' + path)
    })
    moduleTab.value = 'diet'
    try {
      mountView()
      await flushPromises()
      const paths = apiMock.mock.calls.map((c) => c[1] as string)
      expect(paths.length).toBeGreaterThan(0)
      expect(paths.some((p) => p.startsWith('/v1/reports') || p.startsWith('/v1/investments'))).toBe(false)
    } finally {
      moduleTab.value = 'finance'
    }
  })
})
