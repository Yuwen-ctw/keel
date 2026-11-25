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
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/settings' }),
  useRouter: () => ({ replace }),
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
    expect(w.text()).toContain('匯入歷史資料時填入此 ID')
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
