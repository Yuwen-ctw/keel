import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import InvestmentTradesView from './InvestmentTradesView.vue'
import { ApiError } from '../lib/api'
import { clearQueryCache } from '../lib/queryCache'

const trades = {
  items: [
    { trade_id: 't2', event_id: 'e2', date: '2026-11-10', account_name: '美股籃', quantity: '-2', price: '120', fee: '1', tax: '0', amount: '-239', note: '持股校正' },
    { trade_id: 't1', event_id: 'e1', date: '2026-10-01', account_name: '美股籃', quantity: '12.12345', price: '100.5', fee: '1.5', tax: '0', amount: '1220', note: '' },
  ],
}
const summaryHold = { kind: 'holding', instrument_id: 'i1', symbol: 'VT', name: 'Vanguard Total World', quantity: '20', avg_cost: '100', market_value: '2400', unrealized: '400', return_rate: '0.2' }
const hold1: HoldingFixture = {
  account_id: 'a1', account_name: '美股籃', instrument_id: 'i1', symbol: 'VT', name: 'Vanguard Total World', market: 'US', currency: 'USD',
  quantity: '20', avg_cost: '100', cost: '2000', price: '120', price_date: '2026-11-22', price_source: 'yahoo',
  market_value: '2400', unrealized: '400', return_rate: '0.2',
}
interface HoldingFixture {
  account_id: string; account_name: string; instrument_id: string; symbol: string; name: string; market: string; currency: string
  quantity: string; avg_cost: string | null; cost: string; price: string | null; price_date: string; price_source: string
  market_value: string | null; unrealized: string | null; return_rate: string | null
}
let summary: { baskets: { account_id: string }[]; markets: { market: string; currency: string; items: unknown[]; closed: unknown[] }[] }
let holdings: { as_of: string; items: HoldingFixture[] }
// summary 只含啟用中證券帳戶的籃子；a3 為已封存帳戶，不在其中
const baskets = [{ account_id: 'a1' }, { account_id: 'a2' }]
const usd = { id: 'i1', symbol: 'VT', name: 'Vanguard Total World', currency: 'USD' }

// 預設的 API 回應；instrument、tradeList 可覆寫
function fakeApi(instrument: (() => unknown) | unknown = usd, tradeList: unknown = trades) {
  return async (_m: string, path: string) => {
    if (path.startsWith('/v1/instruments/')) return typeof instrument === 'function' ? (instrument as () => unknown)() : instrument
    if (path.startsWith('/v1/investments/holdings')) return holdings
    if (path.startsWith('/v1/investments/summary')) return summary
    return tradeList
  }
}

async function mountAt(id: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/investments/:instrumentId', component: InvestmentTradesView }, { path: '/overview', component: { template: '<i/>' } }],
  })
  await router.push(`/investments/${id}`)
  await router.isReady()
  const w = mount(InvestmentTradesView, { global: { plugins: [router] } })
  await flushPromises()
  return w
}

describe('InvestmentTradesView', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-11-22T04:00:00Z'))
    apiMock.mockReset()
    clearQueryCache()
    summary = { baskets, markets: [{ market: 'US', currency: 'USD', items: [{ ...summaryHold }], closed: [] }] }
    holdings = { as_of: '2026-11-22', items: [{ ...hold1 }] }
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/instruments/')) return usd
      if (path.startsWith('/v1/investments/trades')) return trades
      if (path.startsWith('/v1/investments/holdings')) return holdings
      if (path.startsWith('/v1/investments/summary')) return summary
      throw new Error('unexpected ' + path)
    })
  })

  afterEach(() => vi.useRealTimers())

  it('頁首代號與全名小字', async () => {
    const w = await mountAt('i1')
    expect(apiMock).toHaveBeenCalledWith('GET', '/v1/investments/trades?instrument_id=i1')
    expect(w.get('h1').text()).toBe('VT')
    expect(w.get('[data-testid="full-name"]').text()).toBe('Vanguard Total World')
  })

  it('持股卡片：市值、報酬率標籤、損益（無文字）、股數·均價、現價與日期來源', async () => {
    const w = await mountAt('i1')
    const card = w.get('[data-testid="holding-card"]')
    expect(card.text()).toContain('市值')
    expect(card.get('[data-testid="h-value"]').text()).toBe('US$2,400')
    expect(card.get('[data-testid="h-pill"]').text()).toBe('+20%')
    expect(card.get('[data-testid="h-pill"]').classes()).toContain('pos')
    const pnl = card.get('[data-testid="h-pnl"]')
    expect(pnl.text()).toBe('+US$400')
    expect(pnl.classes()).toContain('pos')
    expect(card.get('[data-testid="kv-first"]').classes()).toContain('kv-first')
    expect(card.get('[data-testid="h-detail"]').text()).toBe('20 股 · US$100')
    expect(card.get('[data-testid="h-price"]').text()).toBe('US$120')
    expect(card.get('[data-testid="h-price-src"]').text()).toBe('11/22 Yahoo')
  })

  it('只有一個帳戶：沒有各帳戶', async () => {
    const w = await mountAt('i1')
    expect(w.find('[data-testid="accounts"]').exists()).toBe(false)
  })

  it('兩個帳戶：各帳戶列帳戶名稱、報酬率標籤、市值、股數·均價、損益', async () => {
    holdings.items.push({ ...hold1, account_id: 'a2', account_name: '複委託', quantity: '5', avg_cost: '130', market_value: '600', unrealized: '-50', return_rate: '-0.0769' })
    const w = await mountAt('i1')
    const rows = w.findAll('[data-testid="account-row"]')
    expect(rows.length).toBe(2)
    expect(w.get('[data-testid="accounts"]').text()).toContain('各帳戶')
    expect(rows[1].get('[data-testid="a-name"]').text()).toBe('複委託')
    expect(rows[1].get('[data-testid="a-pill"]').text()).toBe('−7.69%')
    expect(rows[1].get('[data-testid="a-pill"]').classes()).toContain('neg')
    expect(rows[1].get('[data-testid="a-value"]').text()).toBe('US$600')
    expect(rows[1].get('[data-testid="a-detail"]').text()).toBe('5 股 · US$130')
    expect(rows[1].get('[data-testid="a-pnl"]').text()).toBe('−US$50')
    expect(rows[1].get('[data-testid="a-pnl"]').classes()).toContain('neg')
  })

  it.each(['-5', '0'])('另一帳戶股數為 %s：不顯示各帳戶', async (q) => {
    holdings.items.push({ ...hold1, account_id: 'a2', account_name: '複委託', quantity: q })
    const w = await mountAt('i1')
    expect(w.find('[data-testid="accounts"]').exists()).toBe(false)
  })

  it('已封存帳戶的持股不列入各帳戶，也不計入兩個以上的門檻', async () => {
    holdings.items.push({ ...hold1, account_id: 'a3', account_name: '舊券商', quantity: '3' })
    let w = await mountAt('i1')
    expect(w.find('[data-testid="accounts"]').exists()).toBe(false)
    w.unmount()
    holdings.items.push({ ...hold1, account_id: 'a2', account_name: '複委託', quantity: '5' })
    w = await mountAt('i1')
    expect(w.findAll('[data-testid="a-name"]').map((n) => n.text())).toEqual(['美股籃', '複委託'])
  })

  it('已出清：持股卡片顯示「已出清」，沒有各帳戶，交易照常', async () => {
    summary = { baskets, markets: [{ market: 'US', currency: 'USD', items: [], closed: [{ instrument_id: 'i1', symbol: 'VT' }] }] }
    holdings.items.push({ ...hold1, account_id: 'a2', account_name: '複委託' })
    const w = await mountAt('i1')
    expect(w.get('[data-testid="holding-card"]').text()).toContain('已出清')
    expect(w.find('[data-testid="h-value"]').exists()).toBe(false)
    expect(w.find('[data-testid="accounts"]').exists()).toBe(false)
    expect(w.findAll('[data-testid="trade-row"]').length).toBe(2)
  })

  it('沒有持股也不在已出清：不顯示持股卡片', async () => {
    summary = { baskets, markets: [{ market: 'US', currency: 'USD', items: [], closed: [] }] }
    holdings.items = []
    const w = await mountAt('i1')
    expect(w.find('[data-testid="holding-card"]').exists()).toBe(false)
  })

  it('缺價格：市值、報酬率、損益、現價為「—」', async () => {
    summary.markets[0].items[0] = { ...summaryHold, market_value: null, unrealized: null, return_rate: null }
    holdings.items[0] = { ...hold1, price: null, market_value: null }
    const w = await mountAt('i1')
    expect(w.get('[data-testid="h-value"]').text()).toBe('—')
    expect(w.get('[data-testid="h-pill"]').text()).toBe('—')
    expect(w.get('[data-testid="h-pnl"]').text()).toBe('—')
    expect(w.get('[data-testid="h-price"]').text()).toBe('—')
    expect(w.find('[data-testid="h-price-src"]').exists()).toBe(false)
  })

  it('交易：買進／賣出／校正標籤與顏色，金額不寫支付或收到', async () => {
    apiMock.mockImplementation(fakeApi(usd, { items: [trades.items[0], { ...trades.items[0], trade_id: 't3', note: '' }, trades.items[1]] }))
    const w = await mountAt('i1')
    const kinds = w.findAll('[data-testid="t-kind"]')
    expect(kinds.map((k) => k.text())).toEqual(['校正', '賣出', '買進'])
    expect(kinds[0].classes()).toContain('adjust')
    expect(kinds[1].classes()).toContain('sell')
    expect(kinds[2].classes()).toContain('buy')
    expect(w.findAll('[data-testid="t-amount"]').map((a) => a.text())).toEqual(['US$239', 'US$239', 'US$1,220'])
    const lines = w.findAll('[data-testid="t-line"]').map((l) => l.text())
    expect(lines[0]).toBe('美股籃 · −2 股 · 成交價 US$120')
    expect(lines[2]).toBe('美股籃 · +12.12345 股 · 成交價 US$100.5')
    expect(w.text()).not.toContain('支付')
    expect(w.text()).not.toContain('收到')
    expect(w.get('[data-testid="t-note"]').text()).toBe('持股校正')
    expect(w.findAll('[data-testid="t-note"]').length).toBe(1)
    expect(w.text()).toContain('手續費')
    expect(w.text()).toContain('交易稅')
  })

  it('交易在同一張卡片內分列', async () => {
    const w = await mountAt('i1')
    const card = w.get('[data-testid="trades-card"]')
    expect(card.text()).toContain('交易紀錄')
    expect(card.findAll('[data-testid="trade-row"]').length).toBe(2)
  })

  it.each(['holdings', 'summary'])('持股資料（%s）載入失敗：顯示載入失敗與重試', async (which) => {
    let fail = true
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/instruments/')) return usd
      if (path.startsWith('/v1/investments/trades')) return trades
      if (path.startsWith('/v1/investments/holdings')) {
        if (which === 'holdings' && fail) throw new ApiError(500, 'internal', 'x')
        return holdings
      }
      if (which === 'summary' && fail) throw new ApiError(500, 'internal', 'x')
      return summary
    })
    const w = await mountAt('i1')
    expect(w.get('[role="alert"]').text()).toContain('載入失敗')
    fail = false
    await w.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').exists()).toBe(false)
    expect(w.find('[data-testid="holding-card"]').exists()).toBe(true)
  })

  it('不是今年的日期帶年份，今年維持月/日', async () => {
    apiMock.mockImplementation(fakeApi(usd, { items: [...trades.items, { ...trades.items[1], trade_id: 't0', date: '2025-12-30' }] }))
    const w = await mountAt('i1')
    const dates = w.findAll('strong').map((s) => s.text())
    expect(dates).toEqual(['11/10', '10/01', '2025/12/30'])
  })

  it('已全賣出的美元標的仍加 US$（幣別來自標的 API）', async () => {
    const w = await mountAt('i1')
    expect(w.text()).toContain('US$')
  })

  it('台股標的不加 US$', async () => {
    apiMock.mockImplementation(fakeApi({ ...usd, symbol: '0050', currency: 'TWD' }))
    const w = await mountAt('i3')
    expect(w.text()).not.toContain('US$')
  })

  it('編輯名稱與股債類別：PATCH 後標題更新', async () => {
    document.body.innerHTML = ''
    let current = { ...usd, asset_class: 'equity' }
    apiMock.mockImplementation(async (m: string, path: string, body?: { name: string; asset_class: string }) => {
      if (m === 'PATCH' && path === '/v1/instruments/i1') {
        current = { ...current, ...body }
        return current
      }
      return fakeApi(current)(m, path)
    })
    const w = await mountAt('i1')
    await w.get('[data-testid="edit-instrument"]').trigger('click')
    const el = <T extends HTMLElement>(id: string) => document.querySelector<T>(`[data-testid="${id}"]`)!
    const name = el<HTMLInputElement>('instrument-name')
    name.value = '新名稱'
    name.dispatchEvent(new Event('input'))
    const cls = el<HTMLSelectElement>('instrument-class')
    cls.value = 'bond'
    cls.dispatchEvent(new Event('change'))
    el<HTMLFormElement>('instrument-form').dispatchEvent(new Event('submit'))
    await flushPromises()
    expect(apiMock).toHaveBeenCalledWith('PATCH', '/v1/instruments/i1', { name: '新名稱', asset_class: 'bond' })
    expect(w.get('[data-testid="full-name"]').text()).toBe('新名稱')
  })

  it.each([404, 400])('標的 API 回 %i 顯示「找不到這個標的」', async (status) => {
    apiMock.mockImplementation(fakeApi(() => { throw new ApiError(status, 'not_found', 'x') }))
    const w = await mountAt('bad')
    expect(w.get('[data-testid="not-found"]').text()).toBe('找不到這個標的')
  })

  describe('返回鍵', () => {
    afterEach(() => window.history.replaceState(null, ''))

    it('上一頁是總覽：返回鍵執行 router.back', async () => {
      const w = await mountAt('i1')
      window.history.replaceState({ back: '/overview?tab=inv' }, '')
      const back = vi.spyOn(w.vm.$router, 'back').mockImplementation(() => undefined)
      const push = vi.spyOn(w.vm.$router, 'push')
      await w.get('button[aria-label="回投資組合"]').trigger('click')
      expect(back).toHaveBeenCalledTimes(1)
      expect(push).not.toHaveBeenCalled()
    })

    it('直接開網址：返回鍵導向 /overview?tab=inv', async () => {
      const w = await mountAt('i1')
      window.history.replaceState(null, '')
      const back = vi.spyOn(w.vm.$router, 'back')
      const push = vi.spyOn(w.vm.$router, 'push').mockResolvedValue(undefined)
      await w.get('button[aria-label="回投資組合"]').trigger('click')
      expect(back).not.toHaveBeenCalled()
      expect(push).toHaveBeenCalledWith('/overview?tab=inv')
    })
  })
})
