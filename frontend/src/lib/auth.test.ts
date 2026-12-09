import { beforeEach, describe, expect, it, vi } from 'vitest'

const m = vi.hoisted(() => ({
  initializeApp: vi.fn((o: unknown) => o),
  authObj: {} as { currentUser: unknown },
  initializeAuth: vi.fn(() => m.authObj),
  connectAuthEmulator: vi.fn(),
  cb: null as null | ((u: unknown) => void),
  onAuthStateChanged: vi.fn((_a: unknown, cb: (u: unknown) => void) => {
    m.cb = cb
  }),
}))
vi.mock('firebase/app', () => ({ initializeApp: m.initializeApp }))
vi.mock('firebase/auth', () => ({
  GoogleAuthProvider: { credential: vi.fn() },
  connectAuthEmulator: m.connectAuthEmulator,
  indexedDBLocalPersistence: {},
  initializeAuth: m.initializeAuth,
  onAuthStateChanged: m.onAuthStateChanged,
  signInWithCredential: vi.fn(),
  signOut: vi.fn(),
}))

function mockConfig(cfg: object) {
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => cfg })))
}

describe('initAuth', () => {
  beforeEach(() => {
    vi.resetModules()
    vi.clearAllMocks()
  })

  it('模擬器模式 apiKey 為空時改用佔位金鑰，並連到模擬器', async () => {
    mockConfig({ projectId: 'p', apiKey: '', googleClientId: '', emulatorHost: 'localhost:9099' })
    const { initAuth } = await import('./auth')
    await initAuth()
    const opts = m.initializeApp.mock.calls[0][0] as { apiKey: string }
    expect(opts.apiKey).not.toBe('')
    expect(m.connectAuthEmulator).toHaveBeenCalledWith(expect.anything(), 'http://localhost:9099', expect.anything())
  })

  it('正式模式沿用後端給的 apiKey', async () => {
    mockConfig({ projectId: 'p', apiKey: 'real-key', googleClientId: 'c' })
    const { initAuth } = await import('./auth')
    await initAuth()
    expect((m.initializeApp.mock.calls[0][0] as { apiKey: string }).apiKey).toBe('real-key')
    expect(m.connectAuthEmulator).not.toHaveBeenCalled()
  })

  it('getIdToken 在登入狀態還原前不會提早回 null', async () => {
    mockConfig({ projectId: 'p', apiKey: 'k', googleClientId: 'c' })
    const { getIdToken } = await import('./auth')
    let result: string | null | undefined
    const p = getIdToken().then((t) => (result = t))
    await new Promise((r) => setTimeout(r, 10))
    expect(result).toBeUndefined()
    const user = { uid: 'u', email: 'a@b.c', getIdToken: async () => 'tok' }
    m.authObj.currentUser = user
    m.cb!(user)
    await p
    expect(result).toBe('tok')
  })

  it('initAuth 依序標記 auth-restore 與 route', async () => {
    const k = { mark: vi.fn(), done: vi.fn() }
    ;(window as { keelBoot?: unknown }).keelBoot = k
    mockConfig({ projectId: 'p', apiKey: 'k', googleClientId: 'c' })
    const { initAuth } = await import('./auth')
    await initAuth()
    expect(k.mark.mock.calls).toEqual([['auth-restore']])
    m.cb!(null)
    m.cb!(null)
    expect(k.mark.mock.calls).toEqual([['auth-restore'], ['route']])
    delete (window as { keelBoot?: unknown }).keelBoot
  })

  it('initAuth 失敗時 getIdToken 回 null 而不丟錯', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false })))
    const { getIdToken } = await import('./auth')
    await expect(getIdToken()).resolves.toBeNull()
  })
})

describe('completeGoogleLogin', () => {
  beforeEach(() => {
    vi.resetModules()
    vi.clearAllMocks()
    sessionStorage.clear()
    history.replaceState(null, '', '/login')
  })

  it('使用傳入的 hash（網址上的 fragment 已被清掉）', async () => {
    const { completeGoogleLogin } = await import('./auth')
    // state 不符：證明確實解析了傳入的 hash，而不是因網址沒有 fragment 而回 false
    await expect(completeGoogleLogin('#id_token=x&state=wrong')).rejects.toThrow()
  })

  it('傳入的 hash 不是登入回傳時回 false', async () => {
    const { completeGoogleLogin } = await import('./auth')
    await expect(completeGoogleLogin('')).resolves.toBe(false)
  })
})

describe('signOutAll', () => {
  beforeEach(() => {
    vi.resetModules()
    vi.clearAllMocks()
  })

  it('signOut 完成後立即清空 currentUser，不等 onAuthStateChanged', async () => {
    mockConfig({ projectId: 'p', apiKey: 'k', googleClientId: 'c' })
    const { initAuth, signOutAll, currentUser } = await import('./auth')
    await initAuth()
    currentUser.value = { uid: 'u', email: 'a@b.c' }
    await signOutAll()
    expect(currentUser.value).toBeNull()
  })

  it('signOut 失敗時仍清空 currentUser，並把錯誤往外丟', async () => {
    mockConfig({ projectId: 'p', apiKey: 'k', googleClientId: 'c' })
    const fb = await import('firebase/auth')
    vi.mocked(fb.signOut).mockRejectedValueOnce(new Error('indexedDB failed'))
    const { initAuth, signOutAll, currentUser } = await import('./auth')
    await initAuth()
    currentUser.value = { uid: 'u', email: 'a@b.c' }
    await expect(signOutAll()).rejects.toThrow('indexedDB failed')
    expect(currentUser.value).toBeNull()
  })
})
