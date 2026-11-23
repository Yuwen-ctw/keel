import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
vi.mock('../lib/dates', async (orig) => ({
  ...(await orig<typeof import('../lib/dates')>()),
  todayTaipei: () => '2026-11-19',
}))

import BudgetDetailView from './BudgetDetailView.vue'

const result = {
  budget: { id: 'b1', name: '生活伙食', balance: '27365' },
  opening: '30000',
  items: [
    { entry_id: 'e2', event_id: 'v2', date: '2026-11-18', kind: 'withdrawal', amount: '-120', balance_after: '27365', note: '',
      expense: { item: '午餐', merchant: '麵店', category_name: '餐飲' } },
    { entry_id: 'e1', event_id: 'v1', date: '2026-11-01', kind: 'allocation', amount: '5000', balance_after: '27485', note: '十一月撥款', expense: null },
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

describe('BudgetDetailView', () => {
  beforeEach(() => {
    apiMock.mockReset()
    apiMock.mockResolvedValue(result)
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
})
