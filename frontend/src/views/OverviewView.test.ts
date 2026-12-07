import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { h, nextTick } from 'vue'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import OverviewView from './OverviewView.vue'
import { resetCatalog } from '../lib/catalog'
import { clearQueryCache } from '../lib/queryCache'
import { moduleTab } from '../lib/moduleTab'
import { saveOverviewScroll } from '../lib/overviewNav'
import { trackHistoryNavigation } from '../lib/historyNav'

const router = createRouter({
  history: createMemoryHistory(),
  routes: [
    { path: '/overview', component: { template: '<i/>' } },
    { path: '/:p(.*)*', component: { template: '<i/>' } },
  ],
})
trackHistoryNavigation(router)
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
      return { markets: [], total_value_twd: null, equity_ratio: null, bond_ratio: null, incomplete: false, missing_prices: [], missing_fx: false, excluded: { draft_count: 0 } }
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
  beforeEach(async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-12-05T12:00:00+08:00'))
    window.history.replaceState(null, '')
    await router.replace('/overview')
    resetCatalog()
    clearQueryCache()
    apiMock.mockReset()
    moduleTab.value = 'finance'
    setup()
  })
  afterEach(() => {
    vi.useRealTimers()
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

  it('飲食切回財務時依網址的分頁', async () => {
    const w = mountView()
    await flushPromises()
    await tab(w, '投資組合').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/overview?tab=inv')
    moduleTab.value = 'diet'
    await nextTick()
    moduleTab.value = 'finance'
    await flushPromises()
    expect(pressed(w)).toEqual(['預算執行:false', '資產負債:false', '投資組合:true'])
  })

  it('網址 tab=nw 掛載時停在資產負債', async () => {
    await router.replace('/overview?tab=nw')
    const w = mountView()
    await flushPromises()
    expect(pressed(w)).toEqual(['預算執行:false', '資產負債:true', '投資組合:false'])
    expect(reportPaths().some((p) => /^\/v1\/reports\/net-worth\?/.test(p))).toBe(true)
    expect(reportPaths().some((p) => p.startsWith('/v1/reports/budgets'))).toBe(false)
  })

  it('/overview?tab=xxx 停在預算執行', async () => {
    await router.replace('/overview?tab=xxx')
    const w = mountView()
    await flushPromises()
    expect(pressed(w)).toEqual(['預算執行:true', '資產負債:false', '投資組合:false'])
  })

  it('切換分頁以 replace 更新網址，不增加瀏覽紀錄', async () => {
    const w = mountView()
    await flushPromises()
    const replace = vi.spyOn(router, 'replace')
    const push = vi.spyOn(router, 'push')
    await tab(w, '投資組合').trigger('click')
    await flushPromises()
    expect(replace).toHaveBeenCalled()
    expect(push).not.toHaveBeenCalled()
    expect(router.currentRoute.value.fullPath).toBe('/overview?tab=inv')
    replace.mockRestore()
    push.mockRestore()
  })

  it('期間改變寫入網址；period=year 且 tab=nw：切回預算執行時是今年', async () => {
    await router.replace('/overview?tab=nw&period=year')
    const w = mountView()
    await flushPromises()
    expect(paths().some((p) => p.startsWith('/v1/reports/budgets'))).toBe(false)
    await tab(w, '預算執行').trigger('click')
    await flushPromises()
    expect(paths().filter((p) => p.startsWith('/v1/reports/budgets'))).toEqual(['/v1/reports/budgets?as_of=2026-12-05&year=2026'])
    expect(router.currentRoute.value.fullPath).toBe('/overview?period=year')

    await w.findAll('button').find((b) => b.text() === '本月')!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/overview')
  })

  describe('捲動位置', () => {
    let host: HTMLElement
    beforeEach(() => {
      host = document.createElement('main')
      host.className = 'content'
      document.body.appendChild(host)
    })
    afterEach(() => host.remove())
    const mountInContent = () => mount(OverviewView, { global: { plugins: [router] }, attachTo: host })
    // 模擬以上一頁回到總覽：先到別頁再 router.back()（瀏覽紀錄移動）
    async function arriveByBack(path = '/overview') {
      await router.replace(path)
      await router.push('/records')
      router.back()
      await flushPromises()
    }

    it('以上一頁回到總覽，資料顯示後恢復捲動位置', async () => {
      await arriveByBack()
      window.history.replaceState({ position: 7 }, '')
      saveOverviewScroll(7, 300)
      const pending: (() => void)[] = []
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation((m: string, path: string) =>
        path.startsWith('/v1/reports/budgets') ? new Promise((r) => pending.push(() => r(base(m, path)))) : base(m, path),
      )
      mountInContent()
      await flushPromises()
      expect(host.scrollTop).toBe(0)
      pending.forEach((r) => r())
      await flushPromises()
      expect(host.scrollTop).toBe(300)
    })

    it('飲食分頁時以上一頁回到總覽，之後切到財務：捲到最上方', async () => {
      moduleTab.value = 'diet'
      await arriveByBack()
      window.history.replaceState({ position: 15 }, '')
      saveOverviewScroll(15, 300)
      host.scrollTop = 120
      mountInContent()
      await flushPromises()
      moduleTab.value = 'finance'
      await flushPromises()
      expect(host.scrollTop).toBe(0)
    })

    it('不是以上一頁回到總覽時捲到最上方', async () => {
      window.history.replaceState({ position: 8 }, '')
      host.scrollTop = 120
      mountInContent()
      await flushPromises()
      expect(host.scrollTop).toBe(0)
    })

    it('快取命中：以上一頁回到總覽立即恢復捲動位置', async () => {
      window.history.replaceState({ position: 9 }, '')
      const first = mountInContent()
      await flushPromises()
      first.unmount()
      saveOverviewScroll(9, 300)
      host.scrollTop = 0
      await arriveByBack()
      mountInContent()
      await nextTick()
      expect(host.scrollTop).toBe(300)
      await flushPromises()
      expect(host.scrollTop).toBe(300)
    })

    it('資料載入中先捲到最上方，資料顯示後再恢復', async () => {
      await arriveByBack()
      window.history.replaceState({ position: 10 }, '')
      saveOverviewScroll(10, 300)
      host.scrollTop = 120
      const pending: (() => void)[] = []
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation((m: string, path: string) =>
        path.startsWith('/v1/reports/budgets') ? new Promise((r) => pending.push(() => r(base(m, path)))) : base(m, path),
      )
      mountInContent()
      await flushPromises()
      expect(host.scrollTop).toBe(0)
      pending.forEach((r) => r())
      await flushPromises()
      expect(host.scrollTop).toBe(300)
    })

    it('資料回來前切到別的分頁：不再套用舊的捲動位置', async () => {
      await arriveByBack()
      window.history.replaceState({ position: 11 }, '')
      saveOverviewScroll(11, 300)
      const pending: (() => void)[] = []
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation((m: string, path: string) =>
        path.startsWith('/v1/reports/budgets') ? new Promise((r) => pending.push(() => r(base(m, path)))) : base(m, path),
      )
      const w = mountInContent()
      await flushPromises()
      await tab(w, '資產負債').trigger('click')
      await flushPromises()
      pending.forEach((r) => r())
      await flushPromises()
      expect(host.scrollTop).toBe(0)
    })

    it('資產負債分頁：淨值先回來、走勢仍在載入時不恢復，走勢顯示後才恢復', async () => {
      await arriveByBack('/overview?tab=nw')
      window.history.replaceState({ position: 13 }, '')
      saveOverviewScroll(13, 300)
      const pending: (() => void)[] = []
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation((m: string, path: string) =>
        path.startsWith('/v1/reports/net-worth/series') ? new Promise((r) => pending.push(() => r(base(m, path)))) : base(m, path),
      )
      mountInContent()
      await flushPromises()
      expect(host.scrollTop).toBe(0)
      pending.forEach((r) => r())
      await flushPromises()
      expect(host.scrollTop).toBe(300)
    })

    it('資產負債分頁：走勢載入失敗也恢復捲動位置', async () => {
      await arriveByBack('/overview?tab=nw')
      window.history.replaceState({ position: 14 }, '')
      saveOverviewScroll(14, 300)
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation(async (m: string, path: string) => {
        if (path.startsWith('/v1/reports/net-worth/series')) throw new Error('連線失敗')
        return base(m, path)
      })
      mountInContent()
      await flushPromises()
      expect(host.scrollTop).toBe(300)
    })

    // 以 RouterView 掛載總覽路由，經由實際換頁離開與進入；總覽的瀏覽紀錄位置為 12
    async function mountApp() {
      const r = createRouter({
        history: createMemoryHistory(),
        routes: [
          { path: '/overview', component: OverviewView },
          { path: '/:p(.*)*', component: { render: () => h('i') } },
        ],
      })
      trackHistoryNavigation(r)
      await r.push('/records')
      await r.push('/overview')
      window.history.replaceState({ position: 12 }, '')
      mount({ render: () => h(RouterView) }, { global: { plugins: [r] }, attachTo: host })
      await flushPromises()
      host.scrollTop = 250
      return r
    }
    // 上一頁離開總覽：popstate 時 history.state 已是目的地（位置 11）的紀錄
    async function leaveByBack(r: Awaited<ReturnType<typeof mountApp>>) {
      window.history.replaceState({ position: 11 }, '')
      r.back()
      await flushPromises()
      window.history.replaceState({ position: 12 }, '')
    }

    it('從明細頁以上一頁返回總覽時恢復捲動位置', async () => {
      const r = await mountApp()
      await r.push('/accounts/a1')
      window.history.replaceState({ position: 13 }, '')
      await flushPromises()
      window.history.replaceState({ position: 12 }, '')
      r.back()
      await flushPromises()
      expect(host.scrollTop).toBe(250)
    })

    it('以上一頁離開總覽，再以下一頁回到總覽時恢復捲動位置', async () => {
      const r = await mountApp()
      await leaveByBack(r)
      r.forward()
      await flushPromises()
      expect(host.scrollTop).toBe(250)
    })

    it('以上一頁離開總覽，再以一般導覽（新 push）進入同一位置時捲到最上方', async () => {
      const r = await mountApp()
      await leaveByBack(r)
      await r.push('/overview')
      await flushPromises()
      expect(host.scrollTop).toBe(0)
    })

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
