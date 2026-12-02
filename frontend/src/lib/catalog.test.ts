import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import { CATALOG_REFRESH_MS, initCatalogRefresh, refreshCatalog, reloadCatalog, resetCatalog, useCatalog } from './catalog'

const expenseCalls = () => apiMock.mock.calls.filter((c) => c[1] === '/v1/categories?kind=expense').length

describe('分類快取重新載入', () => {
  beforeEach(() => {
    apiMock.mockReset()
    apiMock.mockResolvedValue({ items: [] })
    resetCatalog()
  })

  it('首次 refreshCatalog 會建立快取並載入一次', async () => {
    refreshCatalog(1000)
    await flushPromises()
    expect(expenseCalls()).toBe(1)
  })

  it('30 秒內第二次 refreshCatalog 不重新載入，超過後會', async () => {
    refreshCatalog(1000)
    refreshCatalog(1000 + CATALOG_REFRESH_MS - 1)
    await flushPromises()
    expect(expenseCalls()).toBe(1)
    refreshCatalog(1000 + CATALOG_REFRESH_MS)
    await flushPromises()
    expect(expenseCalls()).toBe(2)
  })

  it('reloadCatalog 後 30 秒內 refreshCatalog 略過', async () => {
    const t0 = Date.now()
    useCatalog()
    reloadCatalog()
    await flushPromises()
    expect(expenseCalls()).toBe(2)
    refreshCatalog(t0 + 1000)
    await flushPromises()
    expect(expenseCalls()).toBe(2)
  })

  it('resetCatalog 重設節流：重設後立即 refreshCatalog 會載入', async () => {
    refreshCatalog(1000)
    await flushPromises()
    resetCatalog()
    refreshCatalog(2000)
    await flushPromises()
    expect(expenseCalls()).toBe(2)
  })

  it('重新載入失敗時保留舊資料', async () => {
    const first = [{ id: 'c1', kind: 'expense', name: '生活', parent_id: null, status: 'active', merged_into: null }]
    apiMock.mockImplementation(async (_m: string, path: string) => (path === '/v1/categories?kind=expense' ? { items: first } : { items: [] }))
    refreshCatalog(1000)
    await flushPromises()
    apiMock.mockImplementation(async () => {
      throw new Error('offline')
    })
    refreshCatalog(1000 + CATALOG_REFRESH_MS)
    await flushPromises()
    expect(useCatalog().expense.data.value).toEqual(first)
  })

  it('visibilitychange 變 visible 時重新載入，hidden 時不會', async () => {
    let state: DocumentVisibilityState = 'hidden'
    const target = new EventTarget()
    Object.defineProperty(target, 'visibilityState', { get: () => state })
    const doc = target as unknown as Document
    const stop = initCatalogRefresh(doc)
    doc.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(expenseCalls()).toBe(0)
    state = 'visible'
    doc.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(expenseCalls()).toBe(1)
    stop()
    resetCatalog()
    doc.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(expenseCalls()).toBe(1)
  })
})

describe('未登入時不重新載入', () => {
  beforeEach(() => {
    apiMock.mockReset()
    apiMock.mockResolvedValue({ items: [] })
    resetCatalog()
  })

  it('signedIn 回傳 false 時切回前景不發請求', async () => {
    let signed = false
    const target = new EventTarget()
    Object.defineProperty(target, 'visibilityState', { get: () => 'visible' })
    const stop = initCatalogRefresh(target as unknown as Document, () => signed)
    target.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(apiMock).not.toHaveBeenCalled()
    signed = true
    target.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(expenseCalls()).toBe(1)
    stop()
  })
})
