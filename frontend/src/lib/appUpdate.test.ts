import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { RegisterSWOptions } from 'vite-plugin-pwa/types'

type Mod = typeof import('./appUpdate')

function fakeWin() {
  const assign = vi.fn()
  const replace = vi.fn()
  const listeners: Record<string, () => void> = {}
  return {
    assign,
    replace,
    fire: (type: string) => listeners[type]?.(),
    win: {
      addEventListener: (type: string, fn: () => void) => void (listeners[type] = fn),
      removeEventListener: (type: string) => void delete listeners[type],
      clearInterval: globalThis.clearInterval.bind(globalThis),
      location: { href: 'https://app.test/overview', origin: 'https://app.test', assign, replace },
      setInterval: globalThis.setInterval.bind(globalThis),
      setTimeout: globalThis.setTimeout.bind(globalThis),
    } as unknown as Window,
  }
}

let dispose: (() => void) | undefined

async function setup() {
  vi.resetModules()
  const m: Mod = await import('./appUpdate')
  let opts!: RegisterSWOptions
  const updateSW = vi.fn(async () => {
    opts.onNeedReload?.()
  })
  const register = vi.fn((o: RegisterSWOptions) => {
    opts = o
    return updateSW
  })
  const { win, assign, replace, fire } = fakeWin()
  const registration = { update: vi.fn(async () => {}), waiting: {} } as unknown as ServiceWorkerRegistration
  dispose = m.initAppUpdate({ register, win, intervalMs: 1000 })
  opts.onRegisteredSW?.('/sw.js', registration)
  return { m, opts, updateSW, assign, replace, fire, registration }
}

function setVisible() {
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
  document.dispatchEvent(new Event('visibilitychange'))
}

describe('appUpdate', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    dispose?.()
    dispose = undefined
    vi.useRealTimers()
    ;(document.activeElement as HTMLElement | null)?.blur?.()
    document.body.innerHTML = ''
  })

  it('沒有新版時不待套用', async () => {
    const { m } = await setup()
    expect(m.hasPendingUpdate()).toBe(false)
  })

  it('有新版時套用後整頁載入目標網址', async () => {
    const { m, opts, updateSW, assign } = await setup()
    opts.onNeedRefresh?.()
    expect(m.hasPendingUpdate()).toBe(true)
    await m.applyUpdate('https://app.test/settings')
    expect(updateSW).toHaveBeenCalled()
    expect(assign).toHaveBeenCalledWith('https://app.test/settings')
  })

  it('新 SW 遲遲未接管時仍在逾時後載入目標', async () => {
    const { m, opts, updateSW, assign } = await setup()
    updateSW.mockImplementation(async () => {})
    opts.onNeedRefresh?.()
    void m.applyUpdate('https://app.test/records')
    expect(assign).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(3000)
    expect(assign).toHaveBeenCalledWith('https://app.test/records')
    expect(assign).toHaveBeenCalledTimes(1)
  })

  it('回到可見且未輸入中原地套用新版，不新增瀏覽紀錄', async () => {
    const { opts, assign, replace } = await setup()
    opts.onNeedRefresh?.()
    setVisible()
    await vi.advanceTimersByTimeAsync(10)
    expect(replace).toHaveBeenCalledWith('https://app.test/overview')
    expect(assign).not.toHaveBeenCalled()
  })

  it('輸入中回到可見不套用：焦點在輸入框', async () => {
    const { opts, assign } = await setup()
    opts.onNeedRefresh?.()
    const ta = document.createElement('textarea')
    document.body.appendChild(ta)
    ta.focus()
    setVisible()
    await vi.advanceTimersByTimeAsync(10)
    expect(assign).not.toHaveBeenCalled()
  })

  it('輸入中回到可見不套用：聊天有未送出的文字', async () => {
    const { m, opts, assign } = await setup()
    opts.onNeedRefresh?.()
    m.setComposerDirty(true)
    expect(m.isTyping()).toBe(true)
    setVisible()
    await vi.advanceTimersByTimeAsync(10)
    expect(assign).not.toHaveBeenCalled()
  })

  it('回到可見時檢查新版', async () => {
    const { registration } = await setup()
    setVisible()
    expect(registration.update).toHaveBeenCalled()
  })

  it('定期檢查新版', async () => {
    const { registration } = await setup()
    await vi.advanceTimersByTimeAsync(2500)
    expect(registration.update).toHaveBeenCalledTimes(2)
  })

  it('其他分頁套用新版造成的接管不導向本分頁', async () => {
    const { opts, assign } = await setup()
    opts.onNeedRefresh?.()
    opts.onNeedReload?.()
    await vi.advanceTimersByTimeAsync(5000)
    expect(assign).not.toHaveBeenCalled()
  })

  it('新版已被其他分頁啟用時換頁直接載入不等待', async () => {
    const { m, opts, registration, assign, updateSW } = await setup()
    opts.onNeedRefresh?.()
    ;(registration as unknown as { waiting: unknown }).waiting = null
    await m.applyUpdate('https://app.test/records')
    expect(assign).toHaveBeenCalledWith('https://app.test/records')
    expect(updateSW).not.toHaveBeenCalled()
  })

  it('有開著的對話框時回到可見不套用', async () => {
    const { opts, assign } = await setup()
    opts.onNeedRefresh?.()
    const d = document.createElement('div')
    d.setAttribute('role', 'dialog')
    document.body.appendChild(d)
    setVisible()
    await vi.advanceTimersByTimeAsync(10)
    expect(assign).not.toHaveBeenCalled()
  })

  it('頁面上有填過內容的欄位時回到可見不套用', async () => {
    const { m, opts, assign } = await setup()
    opts.onNeedRefresh?.()
    const t = document.createElement('textarea')
    document.body.appendChild(t)
    t.value = '還沒存的長文字'
    expect(m.isTyping()).toBe(true)
    setVisible()
    await vi.advanceTimersByTimeAsync(10)
    expect(assign).not.toHaveBeenCalled()
  })

  it('欄位維持預設值時不視為輸入中', async () => {
    const { m } = await setup()
    const i = document.createElement('input')
    i.defaultValue = '預設'
    document.body.appendChild(i)
    expect(m.isTyping()).toBe(false)
  })

  it('上一頁／下一頁觸發的換頁會被記下一次', async () => {
    const { m, fire } = await setup()
    expect(m.takePopNavigation()).toBe(false)
    fire('popstate')
    expect(m.takePopNavigation()).toBe(true)
    expect(m.takePopNavigation()).toBe(false)
  })

  it('以 replace 套用新版時不新增瀏覽紀錄', async () => {
    const { m, opts, assign, replace } = await setup()
    opts.onNeedRefresh?.()
    await m.applyUpdate('https://app.test/records', { replace: true })
    expect(replace).toHaveBeenCalledWith('https://app.test/records')
    expect(assign).not.toHaveBeenCalled()
  })

  it('解除後不再監聽分頁可見與定期檢查', async () => {
    const { registration } = await setup()
    dispose?.()
    dispose = undefined
    setVisible()
    await vi.advanceTimersByTimeAsync(2500)
    expect(registration.update).not.toHaveBeenCalled()
  })
})
