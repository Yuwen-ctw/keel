import { afterEach, describe, expect, it, vi } from 'vitest'

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
  vi.resetModules()
})

describe('moduleTab', () => {
  it('localStorage 拋錯時仍為 finance', async () => {
    vi.stubGlobal('localStorage', {
      getItem: () => {
        throw new Error('denied')
      },
      setItem: () => {
        throw new Error('denied')
      },
    })
    vi.resetModules()
    const { moduleTab } = await import('./moduleTab')
    expect(moduleTab.value).toBe('finance')
    expect(() => {
      moduleTab.value = 'diet'
    }).not.toThrow()
  })
  it('不合法的值回到 finance', async () => {
    localStorage.setItem('keel.moduleTab', 'bogus')
    vi.resetModules()
    expect((await import('./moduleTab')).moduleTab.value).toBe('finance')
  })
  it('設為 diet 後重新載入讀回 diet', async () => {
    vi.resetModules()
    const a = await import('./moduleTab')
    a.moduleTab.value = 'diet'
    vi.resetModules()
    const b = await import('./moduleTab')
    expect(b.moduleTab.value).toBe('diet')
  })
})
