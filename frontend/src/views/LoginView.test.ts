import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const auth = vi.hoisted(() => ({
  authReady: vi.fn(async () => {}),
  isEmulator: vi.fn(() => false),
  startGoogleLogin: vi.fn(),
  completeGoogleLogin: vi.fn(async (_hash?: string) => false),
  isGoogleRedirectHash: (h: string) => /(^#|&)(id_token|error)=/.test(h),
  emulatorLogin: vi.fn(async () => {}),
  signOutAll: vi.fn(async () => {}),
}))
vi.mock('../lib/auth', () => auth)

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
const resetSession = vi.fn()
vi.mock('../lib/session', () => ({ resetSession: () => resetSession() }))
const replace = vi.fn()
const route = vi.hoisted(() => ({ query: {} as Record<string, string> }))
vi.mock('vue-router', () => ({ useRouter: () => ({ replace }), useRoute: () => route }))

// 登入時預載總覽頁；測試中不載入真正的頁面
vi.mock('./OverviewView.vue', () => ({ default: {} }))

import LoginView from './LoginView.vue'
import { ApiError } from '../lib/api'

describe('LoginView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    auth.authReady.mockResolvedValue(undefined)
    auth.isEmulator.mockReturnValue(false)
    auth.completeGoogleLogin.mockResolvedValue(false)
    route.query = {}
    history.replaceState(null, '', '/login')
  })

  it('authReady 失敗時也會立刻清掉網址上的 #id_token', async () => {
    history.replaceState(null, '', '/login#id_token=secret&state=s')
    auth.authReady.mockRejectedValue(new Error('無法取得登入設定，請稍後再試'))
    const w = mount(LoginView)
    await flushPromises()
    expect(location.hash).toBe('')
    expect(location.pathname).toBe('/login')
    expect(w.text()).toContain('無法取得登入設定，請稍後再試')
  })

  it('把清掉前擷取的 hash 交給 completeGoogleLogin', async () => {
    history.replaceState(null, '', '/login#id_token=secret&state=s')
    mount(LoginView)
    expect(location.hash).toBe('') // 掛載時同步清掉，不等 authReady
    await flushPromises()
    expect(auth.completeGoogleLogin).toHaveBeenCalledWith('#id_token=secret&state=s')
  })

  it('帶 ?reason=forbidden 進入時顯示「此 Google 帳號沒有使用權限」，並拿掉網址的 reason', async () => {
    route.query = { reason: 'forbidden' }
    const w = mount(LoginView)
    await flushPromises()
    expect(w.text()).toContain('此 Google 帳號沒有使用權限')
    expect(replace).toHaveBeenCalledWith({ path: '/login' })
  })

  it('沒有 reason 時不改寫網址', async () => {
    mount(LoginView)
    await flushPromises()
    expect(replace).not.toHaveBeenCalled()
  })

  it('正式模式顯示「使用 Google 登入」按鈕，點擊呼叫 startGoogleLogin', async () => {
    const w = mount(LoginView)
    await flushPromises()
    expect(w.find('input').exists()).toBe(false)
    const btn = w.findAll('button').find((b) => b.text() === '使用 Google 登入')!
    await btn.trigger('click')
    expect(auth.startGoogleLogin).toHaveBeenCalled()
  })

  it('模擬器模式顯示 email 輸入框，送出呼叫 emulatorLogin(email)', async () => {
    auth.isEmulator.mockReturnValue(true)
    apiMock.mockResolvedValue({})
    const w = mount(LoginView)
    await flushPromises()
    expect(w.text()).toContain('本機模擬器登入，輸入任意 email')
    await w.find('input').setValue('me@example.com')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(auth.emulatorLogin).toHaveBeenCalledWith('me@example.com')
    expect(replace).toHaveBeenCalledWith('/overview')
  })

  it('completeGoogleLogin 回 true 後呼叫 /v1/ping，成功則 resetSession 並導向 /overview', async () => {
    auth.completeGoogleLogin.mockResolvedValue(true)
    apiMock.mockResolvedValue({})
    mount(LoginView)
    await flushPromises()
    expect(apiMock).toHaveBeenCalledWith('GET', '/v1/ping')
    expect(resetSession).toHaveBeenCalled()
    expect(replace).toHaveBeenCalledWith('/overview')
  })

  it('/v1/ping 回 403 forbidden 時顯示「此 Google 帳號沒有使用權限」並呼叫 signOutAll', async () => {
    auth.completeGoogleLogin.mockResolvedValue(true)
    apiMock.mockRejectedValue(new ApiError(403, 'forbidden', 'nope'))
    const w = mount(LoginView)
    await flushPromises()
    expect(w.text()).toContain('此 Google 帳號沒有使用權限')
    expect(auth.signOutAll).toHaveBeenCalled()
    expect(replace).not.toHaveBeenCalled()
  })

  it('completeGoogleLogin 丟錯時顯示錯誤訊息', async () => {
    auth.completeGoogleLogin.mockRejectedValue(new Error('登入狀態不符，請重試'))
    const w = mount(LoginView)
    await flushPromises()
    expect(w.text()).toContain('登入狀態不符，請重試')
    expect(replace).not.toHaveBeenCalled()
  })

  it('authReady 失敗時顯示錯誤，按鈕仍可使用', async () => {
    auth.authReady.mockRejectedValue(new Error('無法取得登入設定，請稍後再試'))
    const w = mount(LoginView)
    await flushPromises()
    expect(w.text()).toContain('無法取得登入設定，請稍後再試')
    expect(w.findAll('button').some((b) => b.text() === '使用 Google 登入')).toBe(true)
  })

  it('/v1/ping 回 500 時顯示錯誤、呼叫 signOutAll、不導向', async () => {
    auth.completeGoogleLogin.mockResolvedValue(true)
    apiMock.mockRejectedValue(new ApiError(500, 'internal', '伺服器錯誤'))
    const w = mount(LoginView)
    await flushPromises()
    expect(w.text()).toContain('伺服器錯誤')
    expect(auth.signOutAll).toHaveBeenCalled()
    expect(replace).not.toHaveBeenCalled()
  })

  describe('登入中畫面', () => {
    const hasGoogleButton = (w: ReturnType<typeof mount>) => w.findAll('button').some((b) => b.text() === '使用 Google 登入')

    it('Google 登入回來：讀取登入設定前就顯示登入中，不出現登入按鈕', async () => {
      history.replaceState(null, '', '/login#id_token=secret&state=s')
      auth.authReady.mockReturnValue(new Promise(() => {}))
      const w = mount(LoginView)
      await flushPromises()
      expect(w.text()).toContain('登入中…')
      expect(hasGoogleButton(w)).toBe(false)
    })

    it('導向首頁完成前維持登入中', async () => {
      history.replaceState(null, '', '/login#id_token=secret&state=s')
      auth.completeGoogleLogin.mockResolvedValue(true)
      apiMock.mockResolvedValue({})
      replace.mockReturnValueOnce(new Promise(() => {}))
      const w = mount(LoginView)
      await flushPromises()
      expect(replace).toHaveBeenCalledWith('/overview')
      expect(w.text()).toContain('登入中…')
      expect(hasGoogleButton(w)).toBe(false)
    })

    it('帳號沒有權限：結束登入中，顯示訊息與登入按鈕', async () => {
      history.replaceState(null, '', '/login#id_token=secret&state=s')
      auth.completeGoogleLogin.mockResolvedValue(true)
      apiMock.mockRejectedValue(new ApiError(403, 'forbidden', 'forbidden'))
      const w = mount(LoginView)
      await flushPromises()
      expect(w.text()).toContain('此 Google 帳號沒有使用權限')
      expect(w.text()).not.toContain('登入中…')
      expect(hasGoogleButton(w)).toBe(true)
    })

    it('登入設定載入失敗：顯示錯誤與登入按鈕', async () => {
      history.replaceState(null, '', '/login#id_token=secret&state=s')
      auth.authReady.mockRejectedValue(new Error('無法取得登入設定，請稍後再試'))
      const w = mount(LoginView)
      await flushPromises()
      expect(w.text()).not.toContain('登入中…')
      expect(hasGoogleButton(w)).toBe(true)
    })

    it('網址沒有回傳：直接顯示登入按鈕', async () => {
      const w = mount(LoginView)
      expect(hasGoogleButton(w)).toBe(true)
      expect(w.text()).not.toContain('登入中…')
    })
  })
})
