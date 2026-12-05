import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
vi.mock('../../lib/dates', async (orig) => ({
  ...(await orig<typeof import('../../lib/dates')>()),
  todayTaipei: () => '2026-12-05',
}))

import { createMemoryHistory, createRouter } from 'vue-router'
import InvestmentPanel from './InvestmentPanel.vue'
import { ApiError } from '../../lib/api'
import { resetClosedOpen } from '../../lib/closedOpen'
import { clearQueryCache } from '../../lib/queryCache'

const router = createRouter({
  history: createMemoryHistory(),
  routes: [{ path: '/:p(.*)*', component: { template: '<i/>' } }],
})

type Item = {
  kind: 'holding' | 'cash'; instrument_id?: string; account_id?: string; symbol?: string; name?: string
  quantity?: string; avg_cost?: string; market_value: string | null; unrealized?: string | null; return_rate?: string | null
}
type Market = {
  market: 'TW' | 'US'; currency: 'TWD' | 'USD'; total_value: string | null; total_value_twd: string | null
  return_rate: string | null; xirr: string | null; items: Item[]; closed: { instrument_id: string; symbol: string }[]
}

const tw = (over: Partial<Market> = {}): Market => ({
  market: 'TW', currency: 'TWD', total_value: '1820000', total_value_twd: '1820000', return_rate: '0.312', xirr: '0.098',
  items: [
    { kind: 'holding', instrument_id: 'i1', symbol: '0050', name: '元大台灣50', quantity: '6000.0000', avg_cost: '128.88', market_value: '1102000', unrealized: '328700', return_rate: '0.425' },
    { kind: 'holding', instrument_id: 'i2', symbol: '2330', name: '台積電', quantity: '100', avg_cost: '600', market_value: '57000', unrealized: '-3000', return_rate: '-0.05' },
    { kind: 'cash', account_id: 'a1', name: '某帳戶', market_value: '300000' },
  ],
  closed: [],
  ...over,
})
const us = (over: Partial<Market> = {}): Market => ({
  market: 'US', currency: 'USD', total_value: '1000', total_value_twd: '32000', return_rate: '0.1', xirr: null,
  items: [{ kind: 'holding', instrument_id: 'i3', symbol: 'VT', name: 'Vanguard Total World', quantity: '12.5000', avg_cost: '80', market_value: '1000', unrealized: '100', return_rate: '0.1' }],
  closed: [],
  ...over,
})

function reply(markets: Market[], over: Record<string, unknown> = {}) {
  return {
    markets, total_value_twd: '1852000', equity_ratio: '0.8', bond_ratio: '0.2',
    incomplete: false, missing_prices: [], missing_fx: false, excluded: { draft_count: 0 }, ...over,
  }
}

const mountPanel = () => mount(InvestmentPanel, { global: { plugins: [router] } })
enableAutoUnmount(afterEach)

describe('InvestmentPanel', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetClosedOpen()
    clearQueryCache()
  })

  it('資料第一次顯示時發出 ready', async () => {
    apiMock.mockResolvedValue(reply([tw()]))
    const w = mountPanel()
    expect(w.emitted('ready')).toBeUndefined()
    await flushPromises()
    expect(w.emitted('ready')).toHaveLength(1)
  })

  it('摘要卡片沒有查看明細', async () => {
    apiMock.mockResolvedValue(reply([tw()]))
    const w = mountPanel()
    await flushPromises()
    expect(apiMock.mock.calls.map((c) => c[1])).toEqual(['/v1/investments/summary?as_of=2026-12-05'])
    const sum = w.get('[data-testid="summary"]').text()
    expect(sum).toContain('總市值')
    expect(sum).toContain('1,852,000')
    expect(sum).toContain('股票比重')
    expect(w.get('[data-testid="equity-ratio"]').text()).toBe('80%')
    expect(w.find('[data-testid="inv-detail"]').exists()).toBe(false)
    expect(sum).not.toContain('查看明細')
  })

  it('股票比重為 null 顯示「—」', async () => {
    apiMock.mockResolvedValue(reply([tw()], { equity_ratio: null }))
    const w = mountPanel()
    await flushPromises()
    expect(w.get('[data-testid="equity-ratio"]').text()).toBe('—')
  })

  it('台股、美股為同一張卡片的兩個分組，台股在前，標的列縮排', async () => {
    apiMock.mockResolvedValue(reply([tw(), us()]))
    const w = mountPanel()
    await flushPromises()
    expect(w.findAll('[data-testid="market"]')).toHaveLength(1)
    const groups = w.findAll('[data-testid="market-group"]')
    expect(groups).toHaveLength(2)
    expect(groups.map((g) => g.get('[data-testid="market-title"]').text())).toEqual(['台股', '美股'])
    expect(groups[0].get('[data-testid="market-total"]').text()).toBe('1,820,000')
    expect(groups[0].get('[data-testid="market-rates"]').text()).toContain('報酬率（含息）31.2% · XIRR 9.8%')
    for (const r of w.findAll('[data-testid="holding-row"]')) expect(r.classes()).toContain('indent')
  })

  it('只有台股：只出現台股分組', async () => {
    apiMock.mockResolvedValue(reply([tw()]))
    const w = mountPanel()
    await flushPromises()
    expect(w.findAll('[data-testid="market-group"]')).toHaveLength(1)
    expect(w.find('[data-testid="market-twd"]').exists()).toBe(false)
  })

  it('標的列：代號、報酬率標籤、市值；第二行股數·均價與損益；不顯示名稱；連到 /investments/i1', async () => {
    apiMock.mockResolvedValue(reply([tw()]))
    const w = mountPanel()
    await flushPromises()
    const rows = w.findAll('[data-testid="holding-row"]')
    expect(rows).toHaveLength(2)
    const r = rows[0]
    expect(r.element.tagName).toBe('A')
    expect(r.attributes('href')).toBe('/investments/i1')
    expect(r.get('[data-testid="row-symbol"]').text()).toBe('0050')
    expect(r.get('[data-testid="row-pill"]').text()).toBe('+42.5%')
    expect(r.get('[data-testid="row-pill"]').classes()).toContain('pos')
    expect(r.get('[data-testid="row-value"]').text()).toBe('1,102,000')
    expect(r.get('[data-testid="row-detail"]').text()).toBe('6,000 股 · 均價 128.88')
    expect(r.get('[data-testid="row-pnl"]').text()).toBe('+328,700')
    expect(r.get('[data-testid="row-pnl"]').classes()).toContain('pos')
    expect(r.get('svg').attributes('aria-hidden')).toBe('true')
    expect(r.text()).not.toContain('元大台灣50')
  })

  it('負報酬：標籤與損益為警示色', async () => {
    apiMock.mockResolvedValue(reply([tw()]))
    const w = mountPanel()
    await flushPromises()
    const r = w.findAll('[data-testid="holding-row"]')[1]
    expect(r.get('[data-testid="row-pill"]').text()).toBe('−5%')
    expect(r.get('[data-testid="row-pill"]').classes()).toContain('neg')
    expect(r.get('[data-testid="row-pnl"]').text()).toBe('−3,000')
    expect(r.get('[data-testid="row-pnl"]').classes()).toContain('neg')
  })

  it('報酬率顏色：0 與 null 不上色', async () => {
    apiMock.mockResolvedValue(reply([tw({ items: [
      { kind: 'holding', instrument_id: 'a', symbol: 'C', quantity: '1', avg_cost: '1', market_value: '1', unrealized: '0', return_rate: '0' },
      { kind: 'holding', instrument_id: 'b', symbol: 'D', quantity: '1', avg_cost: '1', market_value: '1', unrealized: null, return_rate: null },
    ] })]))
    const w = mountPanel()
    await flushPromises()
    for (const sel of ['row-pill', 'row-pnl']) {
      for (const e of w.findAll(`[data-testid="${sel}"]`)) {
        expect(e.classes()).not.toContain('pos')
        expect(e.classes()).not.toContain('neg')
      }
    }
  })

  it('缺價格：市值、報酬率標籤、損益為「—」，出現資料不完整提示', async () => {
    apiMock.mockResolvedValue(reply([
      tw({ total_value: null, total_value_twd: null, return_rate: null, xirr: null,
        items: [{ kind: 'holding', instrument_id: 'i1', symbol: '0050', quantity: '6000', avg_cost: '128.88', market_value: null, unrealized: null, return_rate: null }] }),
    ], { incomplete: true, missing_prices: ['0050'], total_value_twd: null }))
    const w = mountPanel()
    await flushPromises()
    expect(w.get('[data-testid="market-total"]').text()).toBe('—')
    expect(w.get('[data-testid="market-rates"]').text()).toContain('報酬率（含息）— · XIRR —')
    const row = w.get('[data-testid="holding-row"]')
    expect(row.get('[data-testid="row-value"]').text()).toBe('—')
    expect(row.get('[data-testid="row-pill"]').text()).toBe('—')
    expect(row.get('[data-testid="row-pnl"]').text()).toBe('—')
    expect(w.text()).toContain('資料不完整：缺 0050')
  })

  it('賣超（股數為負）：不顯示均價', async () => {
    apiMock.mockResolvedValue(reply([tw({ items: [
      { kind: 'holding', instrument_id: 'i1', symbol: '0050', quantity: '-3', market_value: '-300', unrealized: null, return_rate: null },
    ] })]))
    const w = mountPanel()
    await flushPromises()
    expect(w.get('[data-testid="row-detail"]').text()).toBe('−3 股')
  })

  it('現金列：現金 · 帳戶名稱、不可點', async () => {
    apiMock.mockResolvedValue(reply([tw()]))
    const w = mountPanel()
    await flushPromises()
    const c = w.get('[data-testid="cash-row"]')
    expect(c.text()).toContain('現金 · 某帳戶')
    expect(c.text()).toContain('300,000')
    expect(c.element.tagName).toBe('DIV')
    expect(c.classes()).toContain('indent')
    expect(c.find('a').exists()).toBe(false)
  })

  it('已出清 N 檔：預設收合，展開後代號連到標的頁；沒有時不顯示', async () => {
    apiMock.mockResolvedValue(reply([
      tw({ closed: [{ instrument_id: 'x1', symbol: '2412' }, { instrument_id: 'x2', symbol: '2880' }] }), us(),
    ]))
    const w = mountPanel()
    await flushPromises()
    const toggles = w.findAll('[data-testid="closed-toggle"]')
    expect(toggles).toHaveLength(1)
    expect(toggles[0].text()).toContain('已出清 2 檔')
    expect(toggles[0].attributes('aria-expanded')).toBe('false')
    expect(w.findAll('[data-testid="closed-link"]')).toHaveLength(0)
    await toggles[0].trigger('click')
    expect(toggles[0].attributes('aria-expanded')).toBe('true')
    const links = w.findAll('[data-testid="closed-link"]')
    expect(links.map((l) => l.text())).toEqual(['2412', '2880'])
    expect(links[0].attributes('href')).toBe('/investments/x1')
    await toggles[0].trigger('click')
    expect(w.findAll('[data-testid="closed-link"]')).toHaveLength(0)
  })

  it('損益四捨五入後為 0：不上色、不加正負號', async () => {
    apiMock.mockResolvedValue(reply([tw({ items: [
      { kind: 'holding', instrument_id: 'a', symbol: 'A', quantity: '1', avg_cost: '1', market_value: '1', unrealized: '0.4', return_rate: '0' },
    ] })]))
    const w = mountPanel()
    await flushPromises()
    const pnl = w.get('[data-testid="row-pnl"]')
    expect(pnl.text()).toBe('0')
    expect(pnl.classes()).not.toContain('pos')
    expect(pnl.classes()).not.toContain('neg')
    const pill = w.get('[data-testid="row-pill"]')
    expect(pill.classes()).not.toContain('pos')
    expect(pill.classes()).not.toContain('neg')
  })

  it('已出清展開狀態卸載後重新掛載仍保持', async () => {
    apiMock.mockResolvedValue(reply([tw({ closed: [{ instrument_id: 'x1', symbol: '2412' }] })]))
    const w = mountPanel()
    await flushPromises()
    await w.get('[data-testid="closed-toggle"]').trigger('click')
    w.unmount()
    const w2 = mountPanel()
    await flushPromises()
    expect(w2.get('[data-testid="closed-toggle"]').attributes('aria-expanded')).toBe('true')
    expect(w2.findAll('[data-testid="closed-link"]')).toHaveLength(1)
  })

  it('美股：金額 US$，分組小字顯示台幣約當', async () => {
    apiMock.mockResolvedValue(reply([tw(), us()]))
    const w = mountPanel()
    await flushPromises()
    const g = w.findAll('[data-testid="market-group"]')[1]
    expect(g.get('[data-testid="market-total"]').text()).toBe('US$1,000')
    expect(g.get('[data-testid="market-twd"]').text()).toBe('32,000')
    expect(g.get('[data-testid="market-rates"]').text()).toContain('報酬率（含息）10% · XIRR —')
    const r = g.get('[data-testid="holding-row"]')
    expect(r.get('[data-testid="row-value"]').text()).toBe('US$1,000')
    expect(r.get('[data-testid="row-detail"]').text()).toBe('12.5 股 · 均價 US$80')
    expect(r.get('[data-testid="row-pnl"]').text()).toBe('+US$100')
  })

  it('美股台幣約當為 null 時不顯示約當', async () => {
    apiMock.mockResolvedValue(reply([us({ total_value_twd: null })], { incomplete: true, missing_fx: true }))
    const w = mountPanel()
    await flushPromises()
    expect(w.find('[data-testid="market-twd"]').exists()).toBe(false)
  })

  it('缺匯率提示美元匯率；有草稿顯示筆數', async () => {
    apiMock.mockResolvedValue(reply([tw(), us({ total_value_twd: null })], { incomplete: true, missing_fx: true, excluded: { draft_count: 2 } }))
    const w = mountPanel()
    await flushPromises()
    expect(w.text()).toContain('資料不完整：缺 美元匯率')
    expect(w.text()).toContain('另有 2 筆草稿未計入')
  })

  it('沒有市場時不出現市場卡片', async () => {
    apiMock.mockResolvedValue(reply([]))
    const w = mountPanel()
    await flushPromises()
    expect(w.findAll('[data-testid="market"]')).toHaveLength(0)
    expect(w.find('[data-testid="summary"]').exists()).toBe(true)
  })

  it('載入中顯示「載入中…」；失敗顯示「載入失敗」與重試', async () => {
    let rej: (e: unknown) => void = () => undefined
    apiMock.mockReturnValueOnce(new Promise((_, r) => { rej = r }))
    const w = mountPanel()
    expect(w.text()).toContain('載入中…')
    rej(new ApiError(500, 'internal', 'boom'))
    await flushPromises()
    expect(w.text()).toContain('載入失敗')
    apiMock.mockResolvedValueOnce(reply([tw()]))
    await w.findAll('button').find((b) => b.text() === '重試')!.trigger('click')
    await flushPromises()
    expect(w.findAll('[data-testid="market-group"]')).toHaveLength(1)
  })
})
