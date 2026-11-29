import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const KEY = 'keel.fontSize'

async function load() {
  vi.resetModules()
  return await import('./fontSize')
}

const base = () => document.documentElement.style.getPropertyValue('--font-base')

describe('字體大小', () => {
  beforeEach(() => {
    localStorage.clear()
    document.documentElement.style.removeProperty('--font-base')
  })
  afterEach(() => vi.restoreAllMocks())

  it('沒有存值時為標準', async () => {
    const m = await load()
    expect(m.fontSize.value).toBe('md')
    m.applyFontSize()
    expect(base()).toBe('18px')
  })

  it('三段為小 16、標準 18、大 20', async () => {
    const m = await load()
    expect(m.FONT_SIZES).toEqual([
      { key: 'sm', label: '小', px: 16 },
      { key: 'md', label: '標準', px: 18 },
      { key: 'lg', label: '大', px: 20 },
    ])
  })

  it('setFontSize 寫入 localStorage 並設定 --font-base', async () => {
    const m = await load()
    m.setFontSize('lg')
    expect(m.fontSize.value).toBe('lg')
    expect(localStorage.getItem(KEY)).toBe('lg')
    expect(base()).toBe('20px')
  })

  it('重新載入後保留存值', async () => {
    localStorage.setItem(KEY, 'sm')
    const m = await load()
    expect(m.fontSize.value).toBe('sm')
    m.applyFontSize()
    expect(base()).toBe('16px')
  })

  it('存值不合法時當作標準', async () => {
    localStorage.setItem(KEY, 'xl')
    const m = await load()
    expect(m.fontSize.value).toBe('md')
    m.setFontSize('lg')
    expect(localStorage.getItem(KEY)).toBe('lg')
  })

  it('localStorage 丟例外時仍可切換', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    const m = await load()
    expect(m.fontSize.value).toBe('md')
    expect(() => m.setFontSize('sm')).not.toThrow()
    expect(m.fontSize.value).toBe('sm')
    expect(base()).toBe('16px')
  })
})
