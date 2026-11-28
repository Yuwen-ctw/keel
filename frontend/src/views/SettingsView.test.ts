import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const signOutAll = vi.fn(async () => {})
vi.mock('../lib/auth', async () => {
  const { ref } = await import('vue')
  return {
    currentUser: ref({ uid: 'uid-123', email: 'me@example.com' }),
    signOutAll: () => signOutAll(),
  }
})
const resetSession = vi.fn()
vi.mock('../lib/session', () => ({ resetSession: () => resetSession() }))
const replace = vi.fn()
const route = { path: '/settings' }
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ replace }),
}))
const fetchLatestVersion = vi.fn(async () => '2026.11.28（7b1ef63）')
vi.mock('../lib/version', () => ({
  currentVersion: () => '2026.11.27（1234567）',
  fetchLatestVersion: () => fetchLatestVersion(),
}))

import SettingsView from './SettingsView.vue'

const mountView = () =>
  mount(SettingsView, { global: { stubs: { 'router-link': true, 'router-view': true } } })

describe('SettingsView 帳號區塊', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('選單頁顯示目前 email 與帳號 ID（uid）', () => {
    const w = mountView()
    expect(w.text()).toContain('me@example.com')
    expect(w.text()).toContain('uid-123')
  })

  it('食品資料庫選項以「組合」稱呼自訂組合', () => {
    const w = mount(SettingsView, {
      global: { stubs: { 'router-view': true, 'router-link': { template: '<a><slot /></a>' } } },
    })
    expect(w.text()).toContain('食品、組合')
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

  it('最新版本取得失敗時顯示無法取得', async () => {
    fetchLatestVersion.mockResolvedValueOnce('無法取得')
    const w = mountView()
    await flushPromises()
    expect(w.get('[data-testid="version"]').text()).toContain('最新版本無法取得')
  })

  it('按「複製」把 uid 寫入剪貼簿', async () => {
    const writeText = vi.fn(async () => {})
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    const w = mountView()
    await w.findAll('button').find((b) => b.text() === '複製')!.trigger('click')
    expect(writeText).toHaveBeenCalledWith('uid-123')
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
