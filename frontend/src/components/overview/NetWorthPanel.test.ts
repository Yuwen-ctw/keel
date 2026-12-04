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
import NetWorthPanel from './NetWorthPanel.vue'
import { ApiError } from '../../lib/api'
import { resetCatalog } from '../../lib/catalog'
import { clearQueryCache } from '../../lib/queryCache'

const router = createRouter({
  history: createMemoryHistory(),
  routes: [{ path: '/:p(.*)*', component: { template: '<i/>' } }],
})

type Line = { account_id: string; name: string; type: string; currency: string; amount: string | null; amount_twd: string | null; as_of_date: string }
const line = (over: Partial<Line>): Line => ({
  account_id: 'x', name: 'x', type: 'cash', currency: 'TWD', amount: '0', amount_twd: '0', as_of_date: '2026-12-04', ...over,
})

const ACCOUNTS = [
  { id: 'c1', name: '台新活存', currency: 'TWD', status: 'active', type: 'cash', basket_mode: null },
  { id: 'c2', name: '美元活存', currency: 'USD', status: 'active', type: 'cash', basket_mode: null },
  { id: 'b1', name: '富邦證券', currency: 'TWD', status: 'active', type: 'brokerage', basket_mode: 'holdings' },
  { id: 'b2', name: '退休籃子', currency: 'TWD', status: 'active', type: 'brokerage', basket_mode: 'account' },
  { id: 'v1', name: '房子', currency: 'TWD', status: 'active', type: 'valued_asset', basket_mode: null },
  { id: 'l1', name: '房貸', currency: 'TWD', status: 'active', type: 'loan', basket_mode: null },
  { id: 'k1', name: '玉山卡', currency: 'TWD', status: 'active', type: 'credit_card', basket_mode: null },
]

const liveReply = (over: Record<string, unknown> = {}, liveOver: Record<string, unknown> = {}) => ({
  available: true, source: 'live', net_worth: '3482600', incomplete: false, excluded: { draft_count: 0 },
  live: {
    total_assets: '3511000', total_liabilities: '28400', missing: [],
    assets: [
      // 後端順序刻意打亂，畫面應依固定類型順序分組
      line({ account_id: 'v1', name: '房子', type: 'valued_asset', amount: '2000000', amount_twd: '2000000' }),
      line({ account_id: 'b1', name: '富邦證券', type: 'brokerage', amount: '800000', amount_twd: '800000' }),
      line({ account_id: 'c1', name: '台新活存', amount: '576600', amount_twd: '576600' }),
      line({ account_id: 'c2', name: '美元活存', currency: 'USD', amount: '4200', amount_twd: '134400' }),
      line({ account_id: 'b2', name: '退休籃子', type: 'brokerage', amount: '0', amount_twd: '0' }),
    ],
    liabilities: [
      line({ account_id: 'k1', name: '玉山卡', type: 'credit_card', amount: '8400', amount_twd: '8400' }),
      line({ account_id: 'l1', name: '房貸', type: 'loan', amount: '20000', amount_twd: '20000' }),
    ],
    ...liveOver,
  },
  ...over,
})
const seriesReply = { points: [{ date: '2026-11-30', net_worth: '3400000', incomplete: false, source: 'computed' }, { date: '2026-12-05', net_worth: '3482600', incomplete: false, source: 'live' }], excluded: { draft_count: 0 } }

function setup(nw: unknown = liveReply()) {
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path === '/v1/accounts') return { items: ACCOUNTS }
    if (path.startsWith('/v1/reports/net-worth/series')) return seriesReply
    if (path.startsWith('/v1/reports/net-worth')) return nw
    throw new Error('unexpected ' + path)
  })
}

const goTab = vi.fn()
const mountPanel = () => mount(NetWorthPanel, { global: { plugins: [router], provide: { overviewGoTab: goTab } } })
const reportCalls = () => apiMock.mock.calls.map((c) => c[1] as string).filter((p) => p.startsWith('/v1/reports'))
const button = (w: ReturnType<typeof mountPanel>, label: string) => w.findAll('button').find((b) => b.text() === label)

enableAutoUnmount(afterEach)

describe('NetWorthPanel', () => {
  beforeEach(() => {
    apiMock.mockReset()
    goTab.mockReset()
    resetCatalog()
    clearQueryCache()
  })

  it('顯示淨值與資產負債，查詢淨值與近一年走勢', async () => {
    setup()
    const w = mountPanel()
    await flushPromises()
    expect(reportCalls()).toEqual([
      '/v1/reports/net-worth?as_of=2026-12-05',
      '/v1/reports/net-worth/series?from=2025-12-05&to=2026-12-05&interval=month',
    ])
    expect(w.get('[data-testid="nw-headline"]').text()).toBe('3,482,600')
    expect(w.text()).toContain('資產 3,511,000')
    expect(w.text()).toContain('負債 28,400')
  })

  it('走勢預設顯示；收合後隱藏、按鈕變「顯示走勢」，再顯示不發請求', async () => {
    setup()
    const w = mountPanel()
    await flushPromises()
    expect(w.find('[data-testid="trend"]').exists()).toBe(true)
    const toggle = w.get('[data-testid="trend-toggle"]')
    expect(toggle.text()).toBe('收合走勢')
    expect(toggle.attributes('aria-expanded')).toBe('true')

    await toggle.trigger('click')
    expect(w.find('[data-testid="trend"]').exists()).toBe(false)
    expect(toggle.text()).toBe('顯示走勢')
    expect(toggle.attributes('aria-expanded')).toBe('false')

    const before = apiMock.mock.calls.length
    await toggle.trigger('click')
    await flushPromises()
    expect(w.find('[data-testid="trend"]').exists()).toBe(true)
    expect(apiMock.mock.calls.length).toBe(before)
  })

  it('切換走勢區間發一次請求，切回查過的區間不發請求', async () => {
    setup()
    const w = mountPanel()
    await flushPromises()
    expect(button(w, '近一年')!.attributes('aria-pressed')).toBe('true')

    await button(w, '近一月')!.trigger('click')
    await flushPromises()
    expect(reportCalls().at(-1)).toBe('/v1/reports/net-worth/series?from=2026-11-06&to=2026-12-05&interval=day')
    expect(button(w, '近一月')!.attributes('aria-pressed')).toBe('true')
    const count = reportCalls().length

    await button(w, '近一年')!.trigger('click')
    await flushPromises()
    expect(reportCalls()).toHaveLength(count)
    expect(button(w, '近一年')!.attributes('aria-pressed')).toBe('true')
    expect(w.find('[data-testid="trend"]').exists()).toBe(true)
  })

  it('「全部」不帶 from', async () => {
    setup()
    const w = mountPanel()
    await flushPromises()
    await button(w, '全部')!.trigger('click')
    await flushPromises()
    expect(reportCalls().at(-1)).toBe('/v1/reports/net-worth/series?to=2026-12-05&interval=month')
  })

  it('帳戶依類型固定順序分組，標題與帳戶名稱同字級，帳戶列縮排，不顯示更新日期', async () => {
    setup()
    const w = mountPanel()
    await flushPromises()
    const titles = w.findAll('[data-testid="group-title"]')
    expect(titles.map((t) => t.get('.gname').text())).toEqual(['現金存款', '證券', '估值資產', '貸款', '信用卡'])
    expect(titles.map((t) => t.get('.num').text())).toEqual(['711,000', '800,000', '2,000,000', '20,000', '8,400'])
    // 同字級：標題與帳戶名稱共用 row-text
    for (const t of titles) expect(t.classes()).toContain('row-text')
    const rows = w.findAll('[data-testid="account-row"]')
    expect(rows.map((r) => r.get('.aname').text())).toEqual(['台新活存', '美元活存', '富邦證券', '退休籃子', '房子', '房貸', '玉山卡'])
    for (const r of rows) {
      expect(r.classes()).toContain('indent')
      expect(r.get('.aname').classes()).toContain('row-text')
    }
    expect(w.text()).not.toContain('更新')
    expect(w.find('[data-testid="nw-parts-toggle"]').exists()).toBe(false)
  })

  it('美元帳戶顯示台幣金額與原幣小字', async () => {
    setup()
    const w = mountPanel()
    await flushPromises()
    const usd = w.findAll('[data-testid="account-row"]').find((r) => r.text().includes('美元活存'))!
    expect(usd.get('[data-testid="amount"]').text()).toBe('134,400')
    expect(usd.get('[data-testid="orig"]').text()).toBe('US$4,200')
    const twd = w.findAll('[data-testid="account-row"]').find((r) => r.text().includes('台新活存'))!
    expect(twd.find('[data-testid="orig"]').exists()).toBe(false)
  })

  it('缺價格或匯率：金額顯示「—（缺價格或匯率）」並出現資料不完整提示', async () => {
    setup(liveReply({ incomplete: true }, {
      missing: ['USDTWD'],
      assets: [line({ account_id: 'c2', name: '美元活存', currency: 'USD', amount: '4200', amount_twd: null })],
      liabilities: [],
    }))
    const w = mountPanel()
    await flushPromises()
    const row = w.get('[data-testid="account-row"]')
    expect(row.get('[data-testid="amount"]').text()).toBe('—（缺價格或匯率）')
    expect(w.text()).toContain('資料不完整：缺 美元匯率')
  })

  it('尚未記餘額的帳戶只顯示「—」；缺匯率或缺價格才標「缺價格或匯率」', async () => {
    setup(liveReply({}, {
      assets: [
        line({ account_id: 'c1', name: '台新活存', amount: null, amount_twd: null, as_of_date: '' }),
        line({ account_id: 'c2', name: '美元活存', currency: 'USD', amount: '4200', amount_twd: null }),
        line({ account_id: 'b1', name: '富邦證券', type: 'brokerage', amount: null, amount_twd: null }),
      ],
      liabilities: [],
    }))
    const w = mountPanel()
    await flushPromises()
    const text = (n: string) => w.findAll('[data-testid="account-row"]').find((r) => r.text().includes(n))!.get('[data-testid="amount"]').text()
    expect(text('台新活存')).toBe('—')
    expect(text('美元活存')).toBe('—（缺價格或匯率）')
    expect(text('富邦證券')).toBe('—（缺價格或匯率）')
  })

  it('現金與帳戶模式證券連到帳戶明細；持股模式證券切到投資組合分頁；箭頭不給輔助技術', async () => {
    setup()
    const w = mountPanel()
    await flushPromises()
    for (const id of ['c1', 'c2', 'b2', 'v1', 'l1', 'k1']) expect(w.find(`a[href="/accounts/${id}"]`).exists()).toBe(true)
    expect(w.find('a[href="/accounts/b1"]').exists()).toBe(false)

    const hold = w.findAll('[data-testid="account-row"]').find((r) => r.text().includes('富邦證券'))!
    expect(hold.element.tagName).toBe('BUTTON')
    expect(hold.attributes('type')).toBe('button')
    await hold.trigger('click')
    expect(goTab).toHaveBeenCalledWith('inv')

    for (const r of w.findAll('[data-testid="account-row"]')) expect(r.get('svg').attributes('aria-hidden')).toBe('true')
  })

  it('帳戶目錄尚未載入：帳戶列不可點、沒有箭頭；載入後變成連結與按鈕', async () => {
    setup()
    const ok = apiMock.getMockImplementation()!
    let resolveAccounts!: (v: unknown) => void
    apiMock.mockImplementation((m: string, path: string) =>
      path === '/v1/accounts' ? new Promise((r) => { resolveAccounts = r }) : ok(m, path),
    )
    const w = mountPanel()
    await flushPromises()
    const rows = () => w.findAll('[data-testid="account-row"]')
    expect(rows()).toHaveLength(7)
    for (const r of rows()) {
      expect(r.element.tagName).toBe('DIV')
      expect(r.find('svg').exists()).toBe(false)
    }
    expect(w.get('[data-testid="nw-list"]').find('a').exists()).toBe(false)
    expect(w.get('[data-testid="nw-list"]').find('button').exists()).toBe(false)

    resolveAccounts({ items: ACCOUNTS })
    await flushPromises()
    expect(w.find('a[href="/accounts/c1"]').exists()).toBe(true)
    const hold = rows().find((r) => r.text().includes('富邦證券'))!
    expect(hold.element.tagName).toBe('BUTTON')
    await hold.trigger('click')
    expect(goTab).toHaveBeenCalledWith('inv')
  })

  it('快照日：列出組成項目、不可點，並說明沒有各帳戶明細', async () => {
    setup({
      available: true, source: 'computed', net_worth: '3400000', incomplete: false, excluded: { draft_count: 0 },
      snapshot: { date: '2026-11-30', source: 'computed', items: [{ label: '現金', amount_twd: '600000' }, { label: '股票', amount_twd: '2800000' }] },
    })
    const w = mountPanel()
    await flushPromises()
    expect(w.text()).toContain('月底快照（11/30）')
    const items = w.findAll('[data-testid="snapshot-item"]')
    expect(items.map((i) => i.text())).toEqual(['現金600,000', '股票2,800,000'])
    const list = w.get('[data-testid="nw-list"]')
    expect(list.find('a').exists()).toBe(false)
    expect(list.find('button').exists()).toBe(false)
    expect(w.text()).toContain('月底快照只有組成項目，沒有各帳戶明細。')
  })

  it('沒有資料：顯示「這天沒有淨值資料」', async () => {
    setup({ available: false, source: '', net_worth: '0', incomplete: false, excluded: { draft_count: 0 } })
    const w = mountPanel()
    await flushPromises()
    expect(w.text()).toContain('這天沒有淨值資料')
    expect(w.find('[data-testid="nw-list"]').exists()).toBe(false)
  })

  it('有草稿：顯示草稿筆數', async () => {
    setup(liveReply({ excluded: { draft_count: 2 } }))
    const w = mountPanel()
    await flushPromises()
    expect(w.text()).toContain('另有 2 筆草稿未計入')
  })

  it('淨值載入失敗：顯示「載入失敗」與「重試」，重試會重送', async () => {
    setup()
    const ok = apiMock.getMockImplementation()!
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (path.startsWith('/v1/reports/net-worth?')) throw new ApiError(500, 'internal', 'x')
      return ok(m, path)
    })
    const w = mountPanel()
    await flushPromises()
    expect(w.get('[role="alert"]').text()).toContain('載入失敗')
    apiMock.mockImplementation(ok)
    await button(w, '重試')!.trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').exists()).toBe(false)
    expect(w.get('[data-testid="nw-headline"]').text()).toBe('3,482,600')
  })
})
