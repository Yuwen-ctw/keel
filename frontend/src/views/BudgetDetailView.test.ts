import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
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

import BudgetDetailView from './BudgetDetailView.vue'

const result = {
  budget: { id: 'b1', name: '生活伙食', currency: 'TWD', balance: '27365' },
  opening: '30000',
  items: [
    { entry_id: 'e2', event_id: 'v2', date: '2026-11-18', kind: 'withdrawal', amount: '-120', balance_after: '27365', note: '', source_type: '',
      expense: { item: '午餐', merchant: '麵店', category_name: '餐飲' } },
    { entry_id: 'e1', event_id: 'v1', date: '2026-11-01', kind: 'allocation', amount: '5000', balance_after: '27485', note: '十一月撥款', source_type: '', expense: null },
  ],
}

async function mountView() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/budgets/:id', component: BudgetDetailView },
      { path: '/overview', component: { template: '<i/>' } },
    ],
  })
  await router.push('/budgets/b1')
  await router.isReady()
  const w = mount(BudgetDetailView, { global: { plugins: [router] } })
  await flushPromises()
  return w
}

const usdResult = {
  budget: { id: 'b2', name: '旅遊', currency: 'USD', balance: '500' },
  opening: '600',
  items: [
    { entry_id: 'u1', event_id: 'v1', date: '2026-11-18', kind: 'withdrawal', amount: '-12.5', balance_after: '500', note: '', source_type: '', expense: null },
  ],
}

describe('BudgetDetailView', () => {
  beforeEach(() => {
    clock.today = '2026-11-19'
    apiMock.mockReset()
    apiMock.mockResolvedValue(result)
  })

  it('美元預算的餘額與異動以 US$ 顯示', async () => {
    apiMock.mockResolvedValue(usdResult)
    const w = await mountView()
    expect(w.get('[data-testid="bd-balance"]').text()).toBe('US$500')
    expect(w.get('[data-testid="bd-opening"]').text()).toContain('US$600')
    expect(w.text()).toContain('−US$12.50')
    expect(w.get('[data-testid="bd-after"]').text()).toBe('US$500')
  })

  it('顯示名稱、餘額與每列 balance_after、說明', async () => {
    const w = await mountView()
    expect(w.get('[data-testid="bd-name"]').text()).toBe('生活伙食')
    expect(w.get('[data-testid="bd-balance"]').text()).toBe('27,365')
    expect(w.findAll('[data-testid="bd-after"]').map((x) => x.text())).toEqual(['27,365', '27,485'])
    const t = w.text()
    expect(t).toContain('午餐・餐飲')
    expect(t).toContain('十一月撥款')
    expect(t).toContain('+5,000')
    expect(t).toContain('−120')
    expect(t).toContain('明細從開始使用 App 那天起；更早的變化請看 Excel。')
  })

  it('預設本月，切換上個月與全部帶正確的 from、to', async () => {
    const w = await mountView()
    expect(apiMock).toHaveBeenLastCalledWith('GET', '/v1/budgets/b1/entries?from=2026-11-01&to=2026-11-30')
    await w.get('button[aria-label="上個月"]').trigger('click')
    await flushPromises()
    expect(apiMock).toHaveBeenLastCalledWith('GET', '/v1/budgets/b1/entries?from=2026-10-01&to=2026-10-31')
    await w.get('[data-testid="bd-all"]').trigger('click')
    await flushPromises()
    expect(apiMock).toHaveBeenLastCalledWith('GET', '/v1/budgets/b1/entries')
  })
  it('月檢視顯示月初餘額；全部檢視不顯示', async () => {
    const w = await mountView()
    expect(w.get('[data-testid="bd-opening"]').text()).toBe('月初餘額 30,000')
    await w.get('[data-testid="bd-all"]').trigger('click')
    await flushPromises()
    expect(w.find('[data-testid="bd-opening"]').exists()).toBe(false)
  })

  it('該月沒有異動：顯示「本月沒有異動」與切到全部的按鈕', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) =>
      path.includes('from=') ? { ...result, items: [] } : result)
    const w = await mountView()
    expect(w.get('[data-testid="bd-empty"]').text()).toContain('本月沒有異動')
    expect(w.get('[data-testid="bd-opening"]').text()).toBe('月初餘額 30,000')
    await w.get('[data-testid="bd-empty-all"]').trigger('click')
    await flushPromises()
    expect(apiMock).toHaveBeenLastCalledWith('GET', '/v1/budgets/b1/entries')
    expect(w.findAll('[data-testid="bd-row"]').length).toBe(2)
    expect(w.find('[data-testid="bd-empty"]').exists()).toBe(false)
  })

  it('不是今年的列日期帶年份', async () => {
    apiMock.mockResolvedValue({ ...result, items: [{ ...result.items[1], date: '2025-12-30' }, result.items[0]] })
    const w = await mountView()
    const dates = w.findAll('.date').map((d) => d.text())
    expect(dates).toEqual(['2025/12/30', '11/18'])
  })

  it('期初（import 且無備註的撥入）顯示「期初（Excel 匯入）」', async () => {
    apiMock.mockResolvedValue({
      ...result,
      items: [{ entry_id: 'e0', event_id: 'v0', date: '2026-10-01', kind: 'allocation', amount: '1000', balance_after: '1000', note: '', source_type: 'import', expense: null }],
    })
    const w = await mountView()
    expect(w.text()).toContain('期初（Excel 匯入）')
  })

  it('餘額為負：標題顯示「超支 1,200」，不出現「−1,200」', async () => {
    apiMock.mockResolvedValue({ ...result, budget: { ...result.budget, balance: '-1200' }, items: [] })
    const w = await mountView()
    const t = w.get('[data-testid="bd-balance"]').text()
    expect(t).toBe('超支 1,200')
    expect(w.text()).not.toContain('−1,200')
  })

  it('跨年：一月的「上個月」是前一年十二月，to 為 31', async () => {
    clock.today = '2026-01-15'
    apiMock.mockResolvedValue(result)
    const w = await mountView()
    await w.get('button[aria-label="上個月"]').trigger('click')
    await flushPromises()
    expect(apiMock).toHaveBeenLastCalledWith('GET', '/v1/budgets/b1/entries?from=2025-12-01&to=2025-12-31')
  })

  describe('返回鍵', () => {
    afterEach(() => window.history.replaceState(null, ''))

    it('上一頁是總覽：返回鍵執行 router.back', async () => {
      const w = await mountView()
      window.history.replaceState({ back: '/overview?period=year' }, '')
      const back = vi.spyOn(w.vm.$router, 'back').mockImplementation(() => undefined)
      const push = vi.spyOn(w.vm.$router, 'push')
      await w.get('button[aria-label="回總覽"]').trigger('click')
      expect(back).toHaveBeenCalledTimes(1)
      expect(push).not.toHaveBeenCalled()
    })

    it('直接開網址：返回鍵導向 /overview', async () => {
      const w = await mountView()
      window.history.replaceState(null, '')
      const back = vi.spyOn(w.vm.$router, 'back')
      const push = vi.spyOn(w.vm.$router, 'push').mockResolvedValue(undefined)
      await w.get('button[aria-label="回總覽"]').trigger('click')
      expect(back).not.toHaveBeenCalled()
      expect(push).toHaveBeenCalledWith('/overview')
    })
  })
})
