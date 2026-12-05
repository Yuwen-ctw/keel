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
import BudgetPanel from './BudgetPanel.vue'
import { ApiError } from '../../lib/api'
import { clearQueryCache } from '../../lib/queryCache'

const router = createRouter({
  history: createMemoryHistory(),
  routes: [
    { path: '/budgets/:id', component: { template: '<i/>' } },
    { path: '/:p(.*)*', component: { template: '<i/>' } },
  ],
})

type Row = { budget_id: string; name: string; currency: 'TWD' | 'USD'; balance: string; period_in: string; period_out: string }
const row = (over: Partial<Row> = {}): Row => ({
  budget_id: 'x', name: '生活伙食', currency: 'TWD', balance: '700', period_in: '1000', period_out: '300', ...over,
})

function reply(budgets: Row[], draftCount = 0) {
  return { budgets, from: '2026-12-01', to: '2026-12-05', excluded: { draft_count: draftCount, draft_amounts: [] } }
}

const calls = () => apiMock.mock.calls.map((c) => c[1] as string)
// 期間由父層控制：收到 update:period 就回填 prop，模擬總覽以網址帶入
const mountPanel = () => {
  const w = mount(BudgetPanel, {
    props: { period: 'month' as 'month' | 'year', 'onUpdate:period': (p: 'month' | 'year') => w.setProps({ period: p }) },
    global: { plugins: [router] },
  })
  return w
}
const chip = (w: ReturnType<typeof mountPanel>, label: string) => w.findAll('button').find((b) => b.text() === label)!

enableAutoUnmount(afterEach)

describe('BudgetPanel', () => {
  beforeEach(() => {
    apiMock.mockReset()
    clearQueryCache()
  })

  it('主要資料第一次顯示時只通知一次 ready', async () => {
    apiMock.mockResolvedValue(reply([row()]))
    const w = mountPanel()
    expect(w.emitted('ready')).toBeUndefined()
    await flushPromises()
    expect(w.emitted('ready')).toHaveLength(1)
    await chip(w, '今年').trigger('click')
    await flushPromises()
    expect(w.emitted('ready')).toHaveLength(1)
  })

  it('預設本月：查 month=，期間文字為年月', async () => {
    apiMock.mockResolvedValue(reply([row()]))
    const w = mountPanel()
    await flushPromises()
    expect(calls()).toEqual(['/v1/reports/budgets?as_of=2026-12-05&month=2026-12'])
    expect(chip(w, '本月').attributes('aria-pressed')).toBe('true')
    expect(chip(w, '今年').attributes('aria-pressed')).toBe('false')
    expect(w.get('[data-testid="period-text"]').text()).toBe('2026 年 12 月')
  })

  it('按今年查 year=，期間止於今天；再按本月走快取不發請求', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) =>
      path.includes('year=')
        ? reply([row({ period_in: '12000', period_out: '9000' })])
        : reply([row()]),
    )
    const w = mountPanel()
    await flushPromises()
    await chip(w, '今年').trigger('click')
    await flushPromises()
    expect(calls().at(-1)).toBe('/v1/reports/budgets?as_of=2026-12-05&year=2026')
    expect(w.get('[data-testid="period-text"]').text()).toBe('2026/01/01 – 12/05')
    expect(w.get('[data-testid="sum-out"]').text()).toBe('9,000')
    expect(chip(w, '今年').attributes('aria-pressed')).toBe('true')

    await chip(w, '本月').trigger('click')
    await flushPromises()
    expect(calls()).toHaveLength(2)
    expect(w.get('[data-testid="sum-out"]').text()).toBe('300')
    expect(w.get('[data-testid="period-text"]').text()).toBe('2026 年 12 月')
  })

  it('合計依幣別分列，台幣在前、各自的幣別格式', async () => {
    apiMock.mockResolvedValue(reply([
      row({ budget_id: 'u', name: '美股', currency: 'USD', balance: '50', period_in: '100.5', period_out: '50.25' }),
      row({ budget_id: 'a', period_in: '1000', period_out: '300' }),
      row({ budget_id: 'b', name: '娛樂', period_in: '500', period_out: '200' }),
    ]))
    const w = mountPanel()
    await flushPromises()
    expect(w.findAll('[data-testid="sum-in"]').map((e) => e.text())).toEqual(['1,500', 'US$100.50'])
    expect(w.findAll('[data-testid="sum-out"]').map((e) => e.text())).toEqual(['500', 'US$50.25'])
  })

  it('每列連到預算明細，顯示餘額、已用比例與期間金額，箭頭不給輔助技術', async () => {
    apiMock.mockResolvedValue(reply([row()]))
    const w = mountPanel()
    await flushPromises()
    const link = w.get('a[href="/budgets/x"]')
    expect(link.text()).toContain('生活伙食')
    expect(link.get('[data-testid="balance"]').text()).toBe('餘額 700')
    expect(link.get('[data-testid="used"]').text()).toBe('已用 30%')
    expect(link.get('[data-testid="flow"]').text()).toBe('支出 300 · 撥入 1,000')
    expect(link.get('[data-testid="bar"]').attributes('style')).toContain('width: 30%')
    expect(link.get('svg').attributes('aria-hidden')).toBe('true')
  })

  it('超支：顯示「超支 X」並有警示 class，比例超過 100% 也用警示色', async () => {
    apiMock.mockResolvedValue(reply([row({ balance: '-200', period_in: '0', period_out: '1200' })]))
    const w = mountPanel()
    await flushPromises()
    const bal = w.get('[data-testid="balance"]')
    expect(bal.text()).toBe('超支 200')
    expect(bal.classes()).toContain('over')
    expect(w.get('[data-testid="used"]').text()).toBe('已用 120%')
    expect(w.get('[data-testid="used"]').classes()).toContain('over')
    expect(w.get('[data-testid="bar"]').classes()).toContain('over')
    expect(w.get('[data-testid="bar"]').attributes('style')).toContain('width: 100%')
  })

  it('期初已超支：已用 —、進度條滿格警示色', async () => {
    apiMock.mockResolvedValue(reply([row({ balance: '-800', period_in: '0', period_out: '500' })]))
    const w = mountPanel()
    await flushPromises()
    expect(w.get('[data-testid="used"]').text()).toBe('已用 —')
    expect(w.get('[data-testid="bar"]').classes()).toContain('over')
    expect(w.get('[data-testid="bar"]').attributes('style')).toContain('width: 100%')
  })

  it('美元預算的餘額與期間金額用 US$', async () => {
    apiMock.mockResolvedValue(reply([row({ currency: 'USD', balance: '12.5', period_in: '20', period_out: '7.5' })]))
    const w = mountPanel()
    await flushPromises()
    expect(w.get('[data-testid="balance"]').text()).toBe('餘額 US$12.50')
    expect(w.get('[data-testid="flow"]').text()).toBe('支出 US$7.50 · 撥入 US$20')
  })

  it('沒有預算：顯示「尚無預算」', async () => {
    apiMock.mockResolvedValue(reply([]))
    const w = mountPanel()
    await flushPromises()
    expect(w.text()).toContain('尚無預算')
    expect(w.find('a').exists()).toBe(false)
  })

  it('有草稿：顯示草稿筆數', async () => {
    apiMock.mockResolvedValue(reply([row()], 3))
    const w = mountPanel()
    await flushPromises()
    expect(w.text()).toContain('另有 3 筆草稿未計入')
  })

  it('載入中顯示「載入中…」', async () => {
    apiMock.mockReturnValue(new Promise(() => {}))
    const w = mountPanel()
    await flushPromises()
    expect(w.text()).toContain('載入中…')
  })

  it('載入失敗：顯示「載入失敗」與「重試」，重試會重送', async () => {
    apiMock.mockRejectedValueOnce(new ApiError(500, 'internal', 'x'))
    const w = mountPanel()
    await flushPromises()
    expect(w.get('[role="alert"]').text()).toContain('載入失敗')
    apiMock.mockResolvedValue(reply([row()]))
    await chip(w, '重試').trigger('click')
    await flushPromises()
    expect(apiMock).toHaveBeenCalledTimes(2)
    expect(w.find('[role="alert"]').exists()).toBe(false)
    expect(w.text()).toContain('生活伙食')
  })

  it('今年查詢進行中切回本月，今年的回應晚到也不覆蓋本月的資料', async () => {
    let resolveYear!: (v: unknown) => void
    apiMock.mockImplementation((_m: string, path: string) =>
      path.includes('year=')
        ? new Promise((r) => { resolveYear = r })
        : Promise.resolve(reply([row({ period_out: '300' })])),
    )
    const w = mountPanel()
    await flushPromises()
    await chip(w, '今年').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('載入中…')
    await chip(w, '本月').trigger('click')
    await flushPromises()
    resolveYear(reply([row({ period_in: '12000', period_out: '9000' })]))
    await flushPromises()
    expect(chip(w, '本月').attributes('aria-pressed')).toBe('true')
    expect(w.get('[data-testid="sum-out"]').text()).toBe('300')
    expect(w.get('[data-testid="flow"]').text()).toBe('支出 300 · 撥入 1,000')
  })
})
