import { beforeEach, describe, expect, it, vi } from 'vitest'

const m = vi.hoisted(() => ({
  initializeApp: vi.fn((o: unknown) => o),
  initializeAuth: vi.fn(() => ({})),
  connectAuthEmulator: vi.fn(),
  onAuthStateChanged: vi.fn((_a: unknown, cb: (u: null) => void) => cb(null)),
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
})
