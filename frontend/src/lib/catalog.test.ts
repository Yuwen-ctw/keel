import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'

const apiMock = vi.fn()
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import { CATALOG_FAILED, CATALOG_REFRESH_MS, catalogList, categoryLabel, initCatalogRefresh, tagName, refreshCatalog, reloadCatalog, resetCatalog, useCatalog } from './catalog'
import { ApiError } from './api'
import { clearNotice, notice } from './notice'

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

describe('分類名稱', () => {
  const cats = [
    { id: 'p', kind: 'expense', name: '生活', parent_id: null, status: 'active', merged_into: null },
    { id: 'c', kind: 'expense', name: '吃', parent_id: 'p', status: 'active', merged_into: null },
  ]
  it('categoryLabel：目錄尚未載入時為空字串，載入後找不到才是未分類', () => {
    expect(categoryLabel(null, 'c')).toBe('')
    expect(categoryLabel(undefined, 'c')).toBe('')
    expect(categoryLabel([], 'c')).toBe('未分類')
    expect(categoryLabel(cats, 'c')).toBe('生活／吃')
  })
  it('tagName：目錄尚未載入時為空字串，載入後找不到時沿用 id', () => {
    expect(tagName(null, 't1')).toBe('')
    expect(tagName([{ ...cats[0], id: 't1', kind: 'tag', name: '外食' }], 't1')).toBe('外食')
    expect(tagName([], 't9')).toBe('t9')
  })
})

describe('目錄載入失敗', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearNotice()
  })

  it('categoryLabel、tagName：載入失敗時為「—」', () => {
    expect(categoryLabel(CATALOG_FAILED, 'c')).toBe('—')
    expect(tagName(CATALOG_FAILED, 't1')).toBe('—')
  })

  it('catalogList 分辨載入中、失敗與已載入；失敗時全域提示一次，下次 useCatalog 重新載入', async () => {
    let fail = true
    apiMock.mockImplementation(async () => {
      if (fail) throw new ApiError(503, 'unavailable', '服務暫時無法使用')
      return { items: [] }
    })
    const c = useCatalog()
    expect(catalogList(c.expense)).toBeNull()
    await flushPromises()
    expect(catalogList(c.expense)).toBe(CATALOG_FAILED)
    expect(notice.value).toBe('服務暫時無法使用')

    clearNotice()
    fail = false
    useCatalog()
    expect(catalogList(c.expense)).toBeNull()
    await flushPromises()
    expect(catalogList(c.expense)).toEqual([])
    expect(notice.value).toBeNull()
    expect(expenseCalls()).toBe(2)
  })

  it('重新載入失敗但有舊資料時沿用舊資料、不提示', async () => {
    apiMock.mockResolvedValue({ items: [] })
    refreshCatalog(1000)
    await flushPromises()
    apiMock.mockRejectedValue(new ApiError(503, 'unavailable', '服務暫時無法使用'))
    refreshCatalog(1000 + CATALOG_REFRESH_MS)
    await flushPromises()
    expect(catalogList(useCatalog().expense)).toEqual([])
    expect(notice.value).toBeNull()
  })
})

describe('目錄載入失敗提示不隨元件卸載停止', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearNotice()
  })

  it('在元件內首次呼叫 useCatalog、卸載後才載入失敗仍會提示一次', async () => {
    apiMock.mockRejectedValue(new ApiError(503, 'unavailable', '服務暫時無法使用'))
    const w = mount(defineComponent({ setup() { useCatalog(); return () => null } }))
    w.unmount()
    await flushPromises()
    expect(notice.value).toBe('服務暫時無法使用')

    clearNotice()
    useCatalog()
    await flushPromises()
    expect(notice.value).toBe('服務暫時無法使用')
  })
})
