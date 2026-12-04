import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import { createMemoryHistory, createRouter } from 'vue-router'
import OverviewView from './OverviewView.vue'
import { resetCatalog } from '../lib/catalog'
import { clearQueryCache } from '../lib/queryCache'
import { moduleTab } from '../lib/moduleTab'

const router = createRouter({
  history: createMemoryHistory(),
  routes: [{ path: '/:p(.*)*', component: { template: '<i/>' } }],
})
const mountView = () => mount(OverviewView, { global: { plugins: [router] } })

function setup() {
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path === '/v1/accounts') return { items: [] }
    if (path.startsWith('/v1/reports/budgets'))
      return { budgets: [], from: '2026-12-01', to: '2026-12-05', excluded: { draft_count: 0, draft_amounts: [] } }
    if (path.startsWith('/v1/reports/net-worth/series')) return { points: [], excluded: { draft_count: 0 } }
    if (path.startsWith('/v1/reports/net-worth'))
      return { available: false, source: '', net_worth: '0', incomplete: false, excluded: { draft_count: 0 } }
    if (path.startsWith('/v1/investments/summary'))
      return { baskets: [], total_value_twd: null, equity_ratio: null, bond_ratio: null, incomplete: false, missing_prices: [], missing_fx: false, excluded: { draft_count: 0 } }
    if (path.startsWith('/v1/nutrition/summary')) return { period: 'day', from: '', to: '', groups: [], targets: [] }
    if (path.startsWith('/v1/diet/meals')) return { entries: [] }
    if (path.startsWith('/v1/diet/drafts/summary')) return { count: 0, energy: '0' }
    throw new Error('unexpected ' + path)
  })
}

const paths = () => apiMock.mock.calls.map((c) => c[1] as string)
const reportPaths = () => paths().filter((p) => p.startsWith('/v1/reports') || p.startsWith('/v1/investments'))
const tabGroup = (w: ReturnType<typeof mountView>) => w.get('[role="group"][aria-label="財務區塊"]')
const tab = (w: ReturnType<typeof mountView>, label: string) => tabGroup(w).findAll('button').find((b) => b.text() === label)!
const pressed = (w: ReturnType<typeof mountView>) =>
  tabGroup(w).findAll('button').map((b) => `${b.text()}:${b.attributes('aria-pressed')}`)

enableAutoUnmount(afterEach)

describe('OverviewView', () => {
  beforeEach(() => {
    resetCatalog()
    clearQueryCache()
    apiMock.mockReset()
    moduleTab.value = 'finance'
    setup()
  })

  it('掛載後停在預算執行，只呼叫預算報表', async () => {
    const w = mountView()
    await flushPromises()
    expect(pressed(w)).toEqual(['預算執行:true', '資產負債:false', '投資組合:false'])
    expect(reportPaths()).toHaveLength(1)
    expect(reportPaths()[0]).toMatch(/^\/v1\/reports\/budgets\?/)
  })

  it('按資產負債才查淨值與走勢；按投資組合才查投資摘要；切回已開過的分頁不再查詢', async () => {
    const w = mountView()
    await flushPromises()

    await tab(w, '資產負債').trigger('click')
    await flushPromises()
    expect(pressed(w)).toEqual(['預算執行:false', '資產負債:true', '投資組合:false'])
    expect(reportPaths().some((p) => /^\/v1\/reports\/net-worth\?/.test(p))).toBe(true)
    expect(reportPaths().some((p) => p.startsWith('/v1/reports/net-worth/series'))).toBe(true)
    expect(reportPaths().some((p) => p.startsWith('/v1/investments'))).toBe(false)

    await tab(w, '投資組合').trigger('click')
    await flushPromises()
    expect(pressed(w)).toEqual(['預算執行:false', '資產負債:false', '投資組合:true'])
    expect(reportPaths().some((p) => p.startsWith('/v1/investments/summary'))).toBe(true)

    const count = apiMock.mock.calls.length
    await tab(w, '預算執行').trigger('click')
    await tab(w, '資產負債').trigger('click')
    await tab(w, '投資組合').trigger('click')
    await flushPromises()
    expect(apiMock.mock.calls.length).toBe(count)
  })

  it('飲食切回財務時停在預算執行', async () => {
    const w = mountView()
    await flushPromises()
    await tab(w, '投資組合').trigger('click')
    moduleTab.value = 'diet'
    await nextTick()
    moduleTab.value = 'finance'
    await flushPromises()
    expect(pressed(w)).toEqual(['預算執行:true', '資產負債:false', '投資組合:false'])
  })

  it('moduleTab 為 diet 時不呼叫財務總覽 API', async () => {
    moduleTab.value = 'diet'
    mountView()
    await flushPromises()
    expect(paths().length).toBeGreaterThan(0)
    expect(reportPaths()).toHaveLength(0)
  })

  it('分頁載入中切走再切回：不重複發送，回應到達後顯示資料', async () => {
    const pending: ((v: unknown) => void)[] = []
    const base = apiMock.getMockImplementation()!
    apiMock.mockImplementation((m: string, path: string) =>
      path.startsWith('/v1/reports/budgets') || path.startsWith('/v1/reports/net-worth')
        ? new Promise((r) => pending.push(() => r(base(m, path))))
        : base(m, path),
    )
    const w = mountView()
    await flushPromises()
    await tab(w, '資產負債').trigger('click')
    await flushPromises()
    await tab(w, '預算執行').trigger('click')
    await tab(w, '資產負債').trigger('click')
    await tab(w, '預算執行').trigger('click')
    await flushPromises()
    expect(paths().filter((p) => p.startsWith('/v1/reports/budgets'))).toHaveLength(1)
    expect(paths().filter((p) => /^\/v1\/reports\/net-worth\?/.test(p))).toHaveLength(1)
    expect(paths().filter((p) => p.startsWith('/v1/reports/net-worth/series'))).toHaveLength(1)
    expect(w.text()).toContain('載入中…')

    pending.forEach((r) => r(undefined))
    await flushPromises()
    expect(w.text()).not.toContain('載入中…')
    expect(w.text()).toContain('尚無預算')
    expect(reportPaths()).toHaveLength(3)
  })
})
