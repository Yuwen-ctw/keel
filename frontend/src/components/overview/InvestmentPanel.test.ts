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
import { clearQueryCache } from '../../lib/queryCache'

const router = createRouter({
  history: createMemoryHistory(),
  routes: [{ path: '/:p(.*)*', component: { template: '<i/>' } }],
})

type Item = { kind: 'holding' | 'account'; instrument_id?: string; account_id?: string; symbol?: string; name: string; market_value: string | null; return_rate: string | null }
type Market = { market: 'TW' | 'US'; currency: 'TWD' | 'USD'; total_value: string | null; total_value_twd: string | null; return_rate: string | null; xirr: string | null; items: Item[] }

const tw = (over: Partial<Market> = {}): Market => ({
  market: 'TW', currency: 'TWD', total_value: '1820000', total_value_twd: '1820000', return_rate: '0.312', xirr: '0.098',
  items: [
    { kind: 'holding', instrument_id: 'i1', symbol: '0050', name: '元大台灣50', market_value: '1102000', return_rate: '0.425' },
    { kind: 'holding', instrument_id: 'i2', symbol: '2330', name: '台積電', market_value: '500000', return_rate: '-0.05' },
    { kind: 'account', account_id: 'a1', name: '某帳戶模式籃子', market_value: '300000', return_rate: '0.05' },
  ],
  ...over,
})
const us = (over: Partial<Market> = {}): Market => ({
  market: 'US', currency: 'USD', total_value: '1000', total_value_twd: '32000', return_rate: '0.1', xirr: null,
  items: [{ kind: 'holding', instrument_id: 'i3', symbol: 'VT', name: 'Vanguard Total World', market_value: '1000', return_rate: '0.1' }],
  ...over,
})

function reply(markets: Market[], over: Record<string, unknown> = {}) {
  return {
    baskets: [], markets, total_value_twd: '1852000', equity_ratio: '0.8', bond_ratio: '0.2',
    incomplete: false, missing_prices: [], missing_fx: false, excluded: { draft_count: 0 }, ...over,
  }
}

const mountPanel = () => mount(InvestmentPanel, { global: { plugins: [router] } })
enableAutoUnmount(afterEach)

describe('InvestmentPanel', () => {
  beforeEach(() => {
    apiMock.mockReset()
    clearQueryCache()
  })

  it('摘要第一次顯示時只通知一次 ready', async () => {
    apiMock.mockResolvedValue(reply([tw()]))
    const w = mountPanel()
    expect(w.emitted('ready')).toBeUndefined()
    await flushPromises()
    expect(w.emitted('ready')).toHaveLength(1)
  })

  it('摘要卡片顯示總市值、股票比重與連到 /investments 的查看明細', async () => {
    apiMock.mockResolvedValue(reply([tw()]))
    const w = mountPanel()
    await flushPromises()
    expect(apiMock.mock.calls.map((c) => c[1])).toEqual(['/v1/investments/summary?as_of=2026-12-05'])
    const sum = w.get('[data-testid="summary"]').text()
    expect(sum).toContain('總市值')
    expect(sum).toContain('1,852,000')
    expect(sum).toContain('股票比重')
    expect(w.get('[data-testid="equity-ratio"]').text()).toBe('80%')
    expect(w.get('[data-testid="inv-detail"]').attributes('href')).toBe('/investments')
  })

  it('股票比重為 null 顯示「—」', async () => {
    apiMock.mockResolvedValue(reply([tw()], { equity_ratio: null }))
    const w = mountPanel()
    await flushPromises()
    expect(w.get('[data-testid="equity-ratio"]').text()).toBe('—')
  })

  it('只有台股：一張台股卡片', async () => {
    apiMock.mockResolvedValue(reply([tw()]))
    const w = mountPanel()
    await flushPromises()
    const cards = w.findAll('[data-testid="market"]')
    expect(cards).toHaveLength(1)
    expect(cards[0].get('[data-testid="market-title"]').text()).toContain('台股')
    expect(cards[0].get('[data-testid="market-total"]').text()).toBe('1,820,000')
    expect(cards[0].find('[data-testid="market-twd"]').exists()).toBe(false)
  })

  it('台股、美股並存：台股在前；美股小計下方顯示台幣約當', async () => {
    apiMock.mockResolvedValue(reply([tw(), us()]))
    const w = mountPanel()
    await flushPromises()
    const cards = w.findAll('[data-testid="market"]')
    expect(cards.map((c) => c.get('[data-testid="market-title"]').text())).toEqual([
      expect.stringContaining('台股'), expect.stringContaining('美股'),
    ])
    expect(cards[1].get('[data-testid="market-total"]').text()).toBe('US$1,000')
    expect(cards[1].get('[data-testid="market-twd"]').text()).toBe('32,000')
  })

  it('第二行顯示報酬率（含息）與 XIRR；null 顯示「—」', async () => {
    apiMock.mockResolvedValue(reply([tw(), us()]))
    const w = mountPanel()
    await flushPromises()
    const rates = w.findAll('[data-testid="market-rates"]').map((r) => r.text())
    expect(rates[0]).toBe('報酬率（含息）31.2% · XIRR 9.8%')
    expect(rates[1]).toBe('報酬率（含息）10% · XIRR —')
  })

  it('持股列顯示代號、名稱、市值、報酬率；負報酬有警示 class；帳戶列顯示帳戶名稱', async () => {
    apiMock.mockResolvedValue(reply([tw()]))
    const w = mountPanel()
    await flushPromises()
    const rows = w.findAll('[data-testid="holding-row"]')
    expect(rows).toHaveLength(3)
    expect(rows[0].text()).toContain('0050')
    expect(rows[0].text()).toContain('元大台灣50')
    expect(rows[0].text()).toContain('1,102,000')
    expect(rows[0].get('[data-testid="row-rate"]').text()).toBe('42.5%')
    expect(rows[0].get('[data-testid="row-rate"]').classes()).not.toContain('neg')
    expect(rows[1].get('[data-testid="row-rate"]').text()).toBe('−5%')
    expect(rows[1].get('[data-testid="row-rate"]').classes()).toContain('neg')
    expect(rows[2].text()).toContain('某帳戶模式籃子')
    expect(rows[2].find('[data-testid="row-symbol"]').exists()).toBe(false)
    expect(rows[0].element.tagName).toBe('DIV')
  })

  it('缺價格：金額與報酬率顯示「—」，出現資料不完整提示', async () => {
    apiMock.mockResolvedValue(reply([
      tw({ total_value: null, total_value_twd: null, return_rate: null, xirr: null,
        items: [{ kind: 'holding', instrument_id: 'i1', symbol: '0050', name: '元大台灣50', market_value: null, return_rate: null }] }),
    ], { incomplete: true, missing_prices: ['0050'], total_value_twd: null }))
    const w = mountPanel()
    await flushPromises()
    expect(w.get('[data-testid="market-total"]').text()).toBe('—')
    expect(w.get('[data-testid="market-rates"]').text()).toBe('報酬率（含息）— · XIRR —')
    const row = w.get('[data-testid="holding-row"]')
    expect(row.get('[data-testid="row-value"]').text()).toBe('—')
    expect(row.get('[data-testid="row-rate"]').text()).toBe('—')
    expect(w.text()).toContain('資料不完整：缺 0050')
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
    expect(w.findAll('[data-testid="market"]')).toHaveLength(1)
  })
})

describe('InvestmentPanel 細節', () => {
  beforeEach(() => {
    apiMock.mockReset()
    clearQueryCache()
  })

  it('報酬率顏色：正數 pos，負數 neg，0% 與 null 都不上色', async () => {
    apiMock.mockResolvedValue(reply([tw({ items: [
      { kind: 'holding', symbol: 'A', name: 'a', market_value: '1', return_rate: '0.1' },
      { kind: 'holding', symbol: 'B', name: 'b', market_value: '1', return_rate: '-0.1' },
      { kind: 'holding', symbol: 'C', name: 'c', market_value: '1', return_rate: '0' },
      { kind: 'holding', symbol: 'D', name: 'd', market_value: '1', return_rate: null },
    ] })]))
    const w = mountPanel()
    await flushPromises()
    const cls = w.findAll('[data-testid="row-rate"]').map((r) => r.classes())
    expect(cls[0]).toContain('pos')
    expect(cls[1]).toContain('neg')
    for (const c of [cls[2], cls[3]]) {
      expect(c).not.toContain('pos')
      expect(c).not.toContain('neg')
    }
  })

  it('美股台幣約當為 null 時不顯示約當行', async () => {
    apiMock.mockResolvedValue(reply([us({ total_value_twd: null })], { incomplete: true, missing_fx: true }))
    const w = mountPanel()
    await flushPromises()
    expect(w.find('[data-testid="market-twd"]').exists()).toBe(false)
  })
})
