import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const apiMock = vi.fn()
const clock = vi.hoisted(() => ({ today: '2026-11-19' }))
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
vi.mock('../lib/dates', async (orig) => ({
  ...(await orig<typeof import('../lib/dates')>()),
  todayTaipei: () => clock.today,
}))

import InvestmentsView from './InvestmentsView.vue'
import TradesView from './InvestmentTradesView.vue'

const base = {
  account_id: 'a1', account_name: '美股籃', instrument_id: 'i1', symbol: 'VT', name: 'Vanguard Total World',
  market: 'US', currency: 'USD', quantity: '10.12345', avg_cost: '100.5', cost: '1017', price: '110',
  price_date: '2026-11-18', price_source: 'manual', market_value: '1113.5', unrealized: '96.5', return_rate: '0.0949',
}
const holdings = {
  as_of: '2026-11-19',
  items: [
    base,
    { ...base, instrument_id: 'i2', symbol: 'XYZ', name: '缺價', price: null, price_source: '', price_date: '', market_value: null, unrealized: null, return_rate: null },
    { ...base, account_id: 'a2', account_name: '台股', instrument_id: 'i3', symbol: '0050', name: '元大台灣50', market: 'TW', currency: 'TWD',
      avg_cost: '150', price_source: 'twse', market_value: '14000', unrealized: '-1000', return_rate: '-0.0667' },
  ],
}
const trades = {
  items: [
    { trade_id: 't2', event_id: 'e2', date: '2026-11-10', account_name: '美股籃', quantity: '-2', price: '120', fee: '1', tax: '0', amount: '-239', note: '持股校正' },
    { trade_id: 't1', event_id: 'e1', date: '2026-10-01', account_name: '美股籃', quantity: '12.12345', price: '100.5', fee: '1.5', tax: '0', amount: '1220', note: '' },
  ],
}

async function mountAt(path: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/investments', component: InvestmentsView },
      { path: '/overview', component: { template: '<i/>' } },
      { path: '/investments/:instrumentId', component: TradesView },
    ],
  })
  await router.push(path)
  await router.isReady()
  const w = mount(InvestmentsView, { global: { plugins: [router] } })
  await flushPromises()
  return w
}

describe('InvestmentsView', () => {
  beforeEach(() => {
    apiMock.mockReset()
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/investments/holdings')) return holdings
      if (path.startsWith('/v1/investments/summary')) return { total_value_twd: '456789', equity_ratio: '0.94', bond_ratio: '0.06' }
      if (path.startsWith('/v1/investments/trades')) return trades
      if (path.startsWith('/v1/instruments/')) return { id: 'i1', symbol: 'VT', name: 'VT', currency: 'USD' }
      throw new Error('unexpected ' + path)
    })
  })

  it('頂部總市值與股票比重，依帳戶分組顯示持股欄位', async () => {
    const w = await mountAt('/investments')
    expect(w.get('[data-testid="total"]').text()).toBe('456,789')
    expect(w.get('[data-testid="equity-ratio"]').text()).toBe('94%')
    expect(w.text()).toContain('股票比重')
    expect(w.text()).not.toContain('股債比')
    const t = w.text()
    expect(t).toContain('美股籃')
    expect(t).toContain('台股')
    const first = w.findAll('[data-testid="holding"]')[0].text()
    expect(first).toContain('VT')
    expect(first).toContain('10.12345')
    expect(first).toContain('US$100.5')
    expect(first).toContain('US$110')
    expect(first).toContain('11/18')
    expect(first).toContain('手動')
    expect(first).toContain('US$1,113.50')
    expect(first).toContain('+9.49%')
    const tw = w.findAll('[data-testid="holding"]')[2].text()
    expect(tw).not.toContain('US$')
    expect(tw).not.toContain('手動')
    expect(w.findAll('[data-testid="holding"]')[0].attributes('href')).toBe('/investments/i1')
  })

  it('有「回總覽」返回連結', async () => {
    const w = await mountAt('/investments')
    expect(w.get('a[aria-label="回總覽"]').attributes('href')).toBe('/overview')
  })

  it('價格來源：手動、證交所、櫃買中心、Yahoo，未知來源顯示原值', async () => {
    const src = (s: string, id: string) => ({ ...base, instrument_id: id, price_source: s })
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/investments/holdings'))
        return { as_of: '2026-11-19', items: [src('manual', 'a'), src('twse', 'b'), src('tpex', 'c'), src('yahoo', 'd'), src('foo', 'e')] }
      return { total_value_twd: '1', equity_ratio: '0.5', bond_ratio: '0.5' }
    })
    const w = await mountAt('/investments')
    const rows = w.findAll('[data-testid="holding"]').map((r) => r.text())
    expect(rows[0]).toContain('手動')
    expect(rows[1]).toContain('證交所')
    expect(rows[2]).toContain('櫃買中心')
    expect(rows[3]).toContain('Yahoo')
    expect(rows[4]).toContain('foo')
  })

  it('已出清：股數為 0 的標的列在「已出清」並連到交易頁，不混進持股', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/investments/holdings'))
        return {
          as_of: '2026-11-19',
          items: [base, { ...base, instrument_id: 'i9', symbol: '2330', name: '台積電', market: 'TW', currency: 'TWD', quantity: '0', cost: '0', avg_cost: null, price: null, market_value: null, unrealized: null, return_rate: null }],
        }
      return { total_value_twd: '1', equity_ratio: '0.5', bond_ratio: '0.5' }
    })
    const w = await mountAt('/investments')
    expect(apiMock).toHaveBeenCalledWith('GET', '/v1/investments/holdings?as_of=2026-11-19&include_closed=1')
    expect(w.findAll('[data-testid="holding"]').length).toBe(1)
    const closed = w.findAll('[data-testid="closed-holding"]')
    expect(closed.length).toBe(1)
    expect(closed[0].text()).toContain('2330')
    expect(closed[0].attributes('href')).toBe('/investments/i9')
    expect(w.text()).toContain('已出清')
  })

  it('沒有已出清標的時不顯示該區塊', async () => {
    const w = await mountAt('/investments')
    expect(w.find('[data-testid="closed-holding"]').exists()).toBe(false)
    expect(w.text()).not.toContain('已出清')
  })

  it('損益正為綠、負為紅', async () => {
    const w = await mountAt('/investments')
    const rows = w.findAll('[data-testid="holding"]')
    expect(rows[0].get('[data-testid="pl"]').classes()).toContain('pos')
    expect(rows[0].get('[data-testid="rr"]').classes()).toContain('pos')
    expect(rows[2].get('[data-testid="pl"]').classes()).toContain('neg')
    expect(rows[2].get('[data-testid="rr"]').classes()).toContain('neg')
    expect(rows[2].text()).toContain('−1,000')
    expect(rows[2].text()).toContain('−6.67%')
  })

  it('缺價格時顯示「—」且不上色', async () => {
    const w = await mountAt('/investments')
    const r = w.findAll('[data-testid="holding"]')[1]
    expect(r.text()).toContain('現價 —')
    expect(r.get('[data-testid="pl"]').text()).toBe('—')
    expect(r.get('[data-testid="pl"]').classes()).not.toContain('pos')
    expect(r.get('[data-testid="pl"]').classes()).not.toContain('neg')
    expect(r.get('[data-testid="rr"]').text()).toBe('—')
  })

  it('點持股列進入交易頁並載入交易（元件不重用）', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/investments', component: InvestmentsView },
      { path: '/overview', component: { template: '<i/>' } },
        { path: '/investments/:instrumentId', component: TradesView },
      ],
    })
    await router.push('/investments')
    await router.isReady()
    const w = mount({ template: '<RouterView/>' }, { global: { plugins: [router] } })
    await flushPromises()
    await w.findAll('[data-testid="holding"]')[0].trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/investments/i1')
    expect(w.findAll('[data-testid="t-line"]').length).toBe(2)
    // 返回鍵導向總覽的投資組合分頁
    await w.get('button[aria-label="回投資組合"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/overview?tab=inv')
  })

  it('summary 不完整時顯示缺價格提示', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/investments/holdings')) return holdings
      return { total_value_twd: null, equity_ratio: null, bond_ratio: null, incomplete: true, missing_prices: ['VT'], missing_fx: true }
    })
    const w = await mountAt('/investments')
    expect(w.get('[data-testid="inv-missing"]').text()).toBe('資料不完整：缺 VT、美元匯率')
  })
})
