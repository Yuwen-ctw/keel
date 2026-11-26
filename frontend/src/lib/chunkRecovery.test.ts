import { beforeEach, describe, expect, it, vi } from 'vitest'

type Mod = typeof import('./chunkRecovery')

const CSS_ERR = new Error('Unable to preload CSS for /assets/SettingsView-DtcLBAG2.css')
const JS_ERR = new TypeError(
  'Failed to fetch dynamically imported module: https://app.test/assets/SettingsView-abc.js',
)

function fakeWin(opts: { sw?: boolean; caches?: boolean; offline?: boolean } = {}) {
  const store = new Map<string, string>()
  const assign = vi.fn()
  const unregister = vi.fn(async () => true)
  const del = vi.fn(async () => true)
  const win = {
    location: { href: 'https://app.test/overview', assign },
    sessionStorage: {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => void store.set(k, v),
      removeItem: (k: string) => void store.delete(k),
    },
    navigator: {
      onLine: !opts.offline,
      ...(opts.sw === false ? {} : { serviceWorker: { getRegistrations: async () => [{ unregister }, { unregister }] } }),
    },
    caches: opts.caches === false ? undefined : { keys: async () => ['a', 'b'], delete: del },
  } as unknown as Window
  return { win, store, assign, unregister, del }
}

let m: Mod
beforeEach(async () => {
  vi.resetModules()
  m = await import('./chunkRecovery')
})

describe('chunkRecovery', () => {
  it('辨識動態載入失敗與 CSS 預載失敗', () => {
    expect(m.isChunkLoadError(CSS_ERR)).toBe(true)
    expect(m.isChunkLoadError(JS_ERR)).toBe(true)
    expect(m.isChunkLoadError(new TypeError('Importing a module script failed.'))).toBe(true)
    expect(m.isChunkLoadError(new Error('error loading dynamically imported module'))).toBe(true)
    expect(m.isChunkLoadError(new Error('其他錯誤'))).toBe(false)
  })

  it('第一次載入失敗整頁載入目標並記下記號', () => {
    const f = fakeWin()
    m.handleChunkError(JS_ERR, 'https://app.test/settings', { win: f.win })
    expect(f.assign).toHaveBeenCalledWith('https://app.test/settings')
    expect(f.store.get('keel.chunkReloaded')).toBe('https://app.test/settings')
    expect(m.recoveryState.value).toBeNull()
  })

  it('已自動重載過再失敗顯示修復畫面不再重載', () => {
    const f = fakeWin()
    f.store.set('keel.chunkReloaded', 'https://app.test/settings')
    m.handleChunkError(CSS_ERR, 'https://app.test/settings', { win: f.win })
    expect(f.assign).not.toHaveBeenCalled()
    expect(m.recoveryState.value?.stage).toBe('repair')
  })

  it('修復後仍失敗顯示錯誤畫面', () => {
    const f = fakeWin()
    f.store.set('keel.chunkReloaded', 'https://app.test/settings')
    f.store.set('keel.chunkRepaired', '1')
    m.handleChunkError(CSS_ERR, 'https://app.test/settings', { win: f.win })
    expect(f.assign).not.toHaveBeenCalled()
    const s = m.recoveryState.value
    expect(s?.stage).toBe('error')
    expect(s?.url).toBe('https://app.test/settings')
    expect(s?.file).toBe('/assets/SettingsView-DtcLBAG2.css')
    expect(Number.isNaN(Date.parse(s?.at ?? ''))).toBe(false)
  })

  it('修復按鈕註銷 SW 並刪除快取後重新載入', async () => {
    const f = fakeWin()
    f.store.set('keel.chunkReloaded', 'https://app.test/settings')
    m.handleChunkError(CSS_ERR, 'https://app.test/settings', { win: f.win })
    await m.repairAndReload({ win: f.win })
    expect(f.unregister).toHaveBeenCalledTimes(2)
    expect(f.del).toHaveBeenCalledWith('a')
    expect(f.del).toHaveBeenCalledWith('b')
    expect(f.store.get('keel.chunkRepaired')).toBe('1')
    expect(f.store.get('keel.chunkReloaded')).toBe('https://app.test/settings')
    expect(f.assign).toHaveBeenCalledWith('https://app.test/settings')
  })

  it('沒有 serviceWorker 與 caches 時修復仍重新載入', async () => {
    const f = fakeWin({ sw: false, caches: false })
    f.store.set('keel.chunkReloaded', 'https://app.test/settings')
    m.handleChunkError(CSS_ERR, 'https://app.test/settings', { win: f.win })
    await m.repairAndReload({ win: f.win })
    expect(f.assign).toHaveBeenCalledWith('https://app.test/settings')
  })

  it('換頁成功後清除記號', () => {
    const f = fakeWin()
    f.store.set('keel.chunkReloaded', 'x')
    f.store.set('keel.chunkRepaired', '1')
    m.markNavigationOk({ win: f.win })
    expect(f.store.size).toBe(0)
  })

  it('再試一次仍失敗時直接顯示錯誤畫面', () => {
    const f = fakeWin()
    f.store.set('keel.chunkReloaded', 'https://app.test/settings')
    f.store.set('keel.chunkRepaired', '1')
    m.handleChunkError(CSS_ERR, 'https://app.test/settings', { win: f.win })
    m.retry({ win: f.win })
    expect(f.assign).toHaveBeenCalledTimes(1)
    expect(f.assign).toHaveBeenCalledWith('https://app.test/settings')
    m.recoveryState.value = null
    m.handleChunkError(CSS_ERR, 'https://app.test/settings', { win: f.win })
    expect(f.assign).toHaveBeenCalledTimes(1)
    expect(m.recoveryState.value as { stage: string } | null).toMatchObject({ stage: 'error' })
  })

  it('離線時不自動重載也不修復，顯示離線畫面', () => {
    const f = fakeWin({ offline: true })
    m.handleChunkError(JS_ERR, 'https://app.test/settings', { win: f.win })
    expect(f.assign).not.toHaveBeenCalled()
    expect(f.store.size).toBe(0)
    expect(m.recoveryState.value?.stage).toBe('offline')
    expect(m.recoveryState.value?.url).toBe('https://app.test/settings')
  })

  it('非 chunk 錯誤不處理', () => {
    const f = fakeWin()
    m.handleChunkError(new Error('其他錯誤'), 'https://app.test/settings', { win: f.win })
    expect(f.assign).not.toHaveBeenCalled()
    expect(m.recoveryState.value).toBeNull()
  })
})

describe('sessionStorage 無法使用', () => {
  it('無 sessionStorage 時不自動重載，直接顯示修復畫面', () => {
    const f = fakeWin()
    Object.defineProperty(f.win, 'sessionStorage', { get: () => { throw new DOMException('blocked', 'SecurityError') } })
    m.handleChunkError(JS_ERR, 'https://app.test/settings', { win: f.win })
    expect(f.assign).not.toHaveBeenCalled()
    expect(m.recoveryState.value?.stage).toBe('repair')
  })

  it('寫入 sessionStorage 失敗時不自動重載', () => {
    const f = fakeWin()
    ;(f.win.sessionStorage as unknown as { setItem: () => void }).setItem = () => { throw new DOMException('full', 'QuotaExceededError') }
    m.handleChunkError(JS_ERR, 'https://app.test/settings', { win: f.win })
    expect(f.assign).not.toHaveBeenCalled()
    expect(m.recoveryState.value?.stage).toBe('repair')
  })
})

describe('installChunkRecovery', () => {
  async function makeRouter(f: ReturnType<typeof fakeWin>) {
    const { createMemoryHistory, createRouter } = await import('vue-router')
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/ok', component: { template: '<div/>' } },
        { path: '/broken', component: () => Promise.reject(JS_ERR) },
      ],
    })
    m.installChunkRecovery(router, { win: f.win, origin: 'https://app.test' })
    return router
  }

  it('路由頁面載入失敗時以目標網址觸發兜底', async () => {
    const f = fakeWin()
    const router = await makeRouter(f)
    await router.push('/broken').catch(() => {})
    expect(f.assign).toHaveBeenCalledWith('https://app.test/broken')
  })

  it('換頁成功時清除記號', async () => {
    const f = fakeWin()
    f.store.set('keel.chunkReloaded', 'https://app.test/broken')
    const router = await makeRouter(f)
    await router.push('/ok')
    expect(f.store.size).toBe(0)
  })
})
