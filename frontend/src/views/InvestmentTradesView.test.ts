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

const trades = {
  items: [
    { trade_id: 't2', event_id: 'e2', date: '2026-11-10', account_name: '美股籃', quantity: '-2', price: '120', fee: '1', tax: '0', amount: '-239', note: '持股校正' },
    { trade_id: 't1', event_id: 'e1', date: '2026-10-01', account_name: '美股籃', quantity: '12.12345', price: '100.5', fee: '1.5', tax: '0', amount: '1220', note: '' },
  ],
}
const usd = { id: 'i1', symbol: 'VT', name: 'Vanguard Total World', currency: 'USD' }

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
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/instruments/')) return usd
      if (path.startsWith('/v1/investments/trades')) return trades
      throw new Error('unexpected ' + path)
    })
  })

  afterEach(() => vi.useRealTimers())

  it('標題、股數正負、買「支付」、持股校正標「校正」、備註', async () => {
    const w = await mountAt('i1')
    expect(apiMock).toHaveBeenCalledWith('GET', '/v1/investments/trades?instrument_id=i1')
    expect(w.get('h1').text()).toContain('VT')
    const lines = w.findAll('[data-testid="t-line"]').map((l) => l.text())
    expect(lines[0]).toContain('−2')
    expect(lines[0]).toContain('US$120')
    expect(lines[1]).toContain('+12.12345')
    expect(w.findAll('[data-testid="t-amount"]').map((a) => a.text())).toEqual(['校正 US$239', '支付 US$1,220'])
    expect(w.get('[data-testid="t-note"]').text()).toBe('持股校正')
    expect(w.findAll('[data-testid="t-note"]').length).toBe(1)
    expect(w.text()).toContain('手續費')
    expect(w.text()).toContain('交易稅')
  })

  it('賣出（非校正）顯示「收到」', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) =>
      path.startsWith('/v1/instruments/') ? usd : { items: [{ ...trades.items[0], note: '' }] })
    const w = await mountAt('i1')
    expect(w.get('[data-testid="t-amount"]').text()).toBe('收到 US$239')
  })

  it('不是今年的日期帶年份，今年維持月/日', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) =>
      path.startsWith('/v1/instruments/') ? usd : { items: [...trades.items, { ...trades.items[1], trade_id: 't0', date: '2025-12-30' }] })
    const w = await mountAt('i1')
    const dates = w.findAll('strong').map((s) => s.text())
    expect(dates).toEqual(['11/10', '10/01', '2025/12/30'])
  })

  it('已全賣出的美元標的仍加 US$（幣別來自標的 API）', async () => {
    const w = await mountAt('i1')
    expect(w.text()).toContain('US$')
  })

  it('台股標的不加 US$', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) =>
      path.startsWith('/v1/instruments/') ? { ...usd, symbol: '0050', currency: 'TWD' } : trades)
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
      if (path.startsWith('/v1/instruments/')) return current
      return trades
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
    expect(w.get('h1').text()).toContain('新名稱')
  })

  it.each([404, 400])('標的 API 回 %i 顯示「找不到這個標的」', async (status) => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/instruments/')) throw new ApiError(status, 'not_found', 'x')
      return trades
    })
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
