import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'

const signOutAll = vi.fn(async () => {})
vi.mock('../lib/auth', async () => {
  const { ref } = await import('vue')
  return {
    currentUser: ref({ uid: 'abcdefgh12345678', email: 'me@example.com' }),
    signOutAll: () => signOutAll(),
  }
})
const resetSession = vi.fn()
vi.mock('../lib/session', () => ({ resetSession: () => resetSession() }))
const replace = vi.fn()
const route = reactive({ path: '/settings' })
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ replace }),
}))
const fetchLatestVersion = vi.fn(async () => '2026.11.28（7b1ef63）')
vi.mock('../lib/version', () => ({
  currentVersion: () => '2026.11.27（1234567）',
  fetchLatestVersion: () => fetchLatestVersion(),
}))
const fetchTodayUsage = vi.fn(async () => '123.5k / 500.0k')
const showNotice = vi.fn()
vi.mock('../lib/notice', () => ({ showNotice: (...a: unknown[]) => showNotice(...a) }))
vi.mock('../lib/aiUsage', () => ({ fetchTodayUsage: () => fetchTodayUsage() }))

import { reactive } from 'vue'
import SettingsView from './SettingsView.vue'

enableAutoUnmount(afterEach)

const mountView = () =>
  mount(SettingsView, { global: { stubs: { 'router-link': true, 'router-view': true } } })

describe('SettingsView 帳號區塊', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('選單頁顯示目前 email 與完整帳號 ID', () => {
    const w = mountView()
    expect(w.text()).toContain('me@example.com')
    expect(w.get('[data-testid="uid"]').text()).toBe('abcdefgh12345678')
  })

  it('複製按鈕為圖示按鈕，aria-label 為「複製帳號 ID」', () => {
    const w = mountView()
    const btn = w.get('button[aria-label="複製帳號 ID"]')
    expect(btn.text()).toBe('')
    expect(btn.find('svg').exists()).toBe(true)
  })

  it('複製成功後圖示變打勾，2 秒後恢復，不顯示提示', async () => {
    vi.useFakeTimers()
    try {
      const writeText = vi.fn(async () => {})
      Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
      const w = mountView()
      const btn = w.get('button[aria-label="複製帳號 ID"]')
      const before = btn.find('path').attributes('d')
      await btn.trigger('click')
      await flushPromises()
      expect(writeText).toHaveBeenCalledWith('abcdefgh12345678')
      expect(btn.find('path').attributes('d')).toBe('M5 12l5 5 9-10')
      expect(showNotice).not.toHaveBeenCalled()
      vi.advanceTimersByTime(2000)
      await flushPromises()
      expect(btn.find('path').attributes('d')).toBe(before)
    } finally {
      vi.useRealTimers()
    }
  })

  it('複製失敗顯示長按提示', async () => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: vi.fn(async () => { throw new Error('x') }) }, configurable: true })
    const w = mountView()
    await w.get('button[aria-label="複製帳號 ID"]').trigger('click')
    await flushPromises()
    expect(showNotice).toHaveBeenCalledWith('無法複製，請長按帳號 ID 手動複製')
  })

  it('食品資料庫選項的說明為「食品、自訂組合」', () => {
    const w = mount(SettingsView, {
      global: { stubs: { 'router-view': true, 'router-link': { template: '<a><slot /></a>' } } },
    })
    expect(w.text()).toContain('食品、自訂組合')
    expect(w.text()).not.toContain('料理')
  })

  it('帳號 ID 下方不再有匯入說明', () => {
    const w = mountView()
    expect(w.text()).not.toContain('匯入歷史資料')
  })

  it('版本區塊顯示當前版本與最新版本', async () => {
    const w = mountView()
    await flushPromises()
    const rows = w.get('[data-testid="version"]').findAll('.row').map((r) => r.text())
    expect(rows).toEqual(['當前版本2026.11.27（1234567）', '最新版本2026.11.28（7b1ef63）'])
  })

  it('直接進入設定子頁時不呼叫版本 API', async () => {
    route.path = '/settings/accounts'
    try {
      mountView()
      await flushPromises()
      expect(fetchLatestVersion).not.toHaveBeenCalled()
    } finally {
      route.path = '/settings'
    }
  })

  it('帳號區塊在帳號 ID 與登出之間顯示今日 AI 用量', async () => {
    const w = mountView()
    await flushPromises()
    const rows = w.get('[aria-label="帳號"]').findAll('.row').map((r) => r.text())
    expect(rows[2]).toBe('今日 AI 用量123.5k / 500.0k')
    expect(rows[1]).toContain('帳號 ID')
  })

  it('今日 AI 用量讀取中顯示讀取中…', async () => {
    fetchTodayUsage.mockReturnValueOnce(new Promise(() => {}))
    const w = mountView()
    await flushPromises()
    expect(w.get('[aria-label="帳號"]').text()).toContain('今日 AI 用量讀取中…')
  })

  it('直接進入子頁時不讀取今日用量，回到選單時讀取', async () => {
    route.path = '/settings/accounts'
    try {
      mountView()
      await flushPromises()
      expect(fetchTodayUsage).not.toHaveBeenCalled()
      route.path = '/settings'
      await flushPromises()
      expect(fetchTodayUsage).toHaveBeenCalledTimes(1)
    } finally {
      route.path = '/settings'
    }
  })

  it('每次回到選單都重新讀取今日用量', async () => {
    mountView()
    await flushPromises()
    route.path = '/settings/accounts'
    await flushPromises()
    route.path = '/settings'
    await flushPromises()
    expect(fetchTodayUsage).toHaveBeenCalledTimes(2)
    expect(fetchLatestVersion).toHaveBeenCalledTimes(1)
  })

  it('最新版本取得失敗時顯示無法取得', async () => {
    fetchLatestVersion.mockResolvedValueOnce('無法取得')
    const w = mountView()
    await flushPromises()
    expect(w.get('[data-testid="version"]').text()).toContain('最新版本無法取得')
  })

  it('按「登出」呼叫 signOutAll、resetSession 並導向 /login', async () => {
    const w = mountView()
    await w.findAll('button').find((b) => b.text() === '登出')!.trigger('click')
    await flushPromises()
    expect(signOutAll).toHaveBeenCalled()
    expect(resetSession).toHaveBeenCalled()
    expect(replace).toHaveBeenCalledWith('/login')
  })
})

describe('SettingsView 顯示區塊', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
  })

  it('字體大小三段切換，目前值為按下狀態，點選後更新', async () => {
    const { fontSize } = await import('../lib/fontSize')
    fontSize.value = 'md'
    const w = mountView()
    const group = w.get('[aria-label="顯示"] [role="group"][aria-label="字體大小"]')
    const btns = group.findAll('button')
    expect(btns.map((b) => b.text())).toEqual(['小', '標準', '大'])
    expect(btns[1].attributes('aria-pressed')).toBe('true')
    await btns[2].trigger('click')
    expect(fontSize.value).toBe('lg')
    expect(btns[2].attributes('aria-pressed')).toBe('true')
    expect(document.documentElement.style.getPropertyValue('--font-base')).toBe('20px')
  })

  it('顯示區塊列出金額單位', () => {
    const w = mountView()
    const block = w.get('[aria-label="顯示"]')
    expect(block.text()).toContain('金額單位')
    expect(block.text()).toContain('新台幣（美元另標 US$）')
  })

  it('子頁不顯示顯示區塊', async () => {
    route.path = '/settings/accounts'
    const w = mountView()
    expect(w.find('[aria-label="顯示"]').exists()).toBe(false)
    route.path = '/settings'
  })
})

describe('SettingsView 返回', () => {
  const backTo = () => {
    const w = mount(SettingsView, {
      global: { stubs: { 'router-view': true, 'router-link': { props: ['to'], template: '<a :data-to="to"><slot /></a>' } } },
    })
    return w.get('.back')
  }
  afterEach(() => {
    route.path = '/settings'
    history.replaceState(null, '')
  })

  it('子頁清單返回設定選單', () => {
    route.path = '/settings/foods'
    const a = backTo()
    expect(a.attributes('data-to')).toBe('/settings')
    expect(a.attributes('aria-label')).toBe('回到設定選單')
  })

  it('食品頁返回食品清單，不退出食品資料庫', () => {
    route.path = '/settings/foods/f1'
    const a = backTo()
    expect(a.attributes('data-to')).toBe('/settings/foods')
    expect(a.attributes('aria-label')).toBe('回到食品資料庫')
  })

  it('上一頁是帶關鍵字的清單時保留關鍵字', () => {
    history.replaceState({ back: '/settings/foods?q=%E7%B4%AB%E7%B1%B3' }, '')
    route.path = '/settings/foods/tfda/t1'
    expect(backTo().attributes('data-to')).toBe('/settings/foods?q=%E7%B4%AB%E7%B1%B3')
  })

  it('上一頁不是清單時直接回清單', () => {
    history.replaceState({ back: '/diet/records' }, '')
    route.path = '/settings/foods/f1'
    expect(backTo().attributes('data-to')).toBe('/settings/foods')
  })
})
