import { beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, ref } from 'vue'
import { flushPromises } from '@vue/test-utils'

vi.mock('./api', async (orig) => ({ ...(await orig<typeof import('./api')>()), api: vi.fn() }))
import { ApiError, api } from './api'
import { clearQueryCache, peekCache } from './queryCache'
import { useCachedResource } from './useCachedResource'

const apiMock = vi.mocked(api)

describe('useCachedResource', () => {
  beforeEach(() => {
    apiMock.mockReset()
    clearQueryCache()
  })

  it('首次無快取：loading 後取得資料', async () => {
    apiMock.mockResolvedValue({ n: 1 })
    const r = useCachedResource<{ n: number }>(() => '/v1/a')
    expect(r.loading.value).toBe(true)
    expect(r.data.value).toBeNull()
    await flushPromises()
    expect(r.loading.value).toBe(false)
    expect(r.data.value).toEqual({ n: 1 })
    expect(r.error.value).toBeNull()
  })

  it('無快取且失敗：設定 error', async () => {
    apiMock.mockRejectedValue(new ApiError(500, 'x', '壞了'))
    const r = useCachedResource(() => '/v1/a')
    await flushPromises()
    expect(r.error.value?.message).toBe('壞了')
    expect(r.loading.value).toBe(false)
  })

  it('非 ApiError 轉成預設錯誤', async () => {
    apiMock.mockRejectedValue(new Error('net'))
    const r = useCachedResource(() => '/v1/a')
    await flushPromises()
    expect(r.error.value?.code).toBe('internal')
  })

  it('path A → B → A：第二次 A 不發請求', async () => {
    apiMock.mockImplementation(async (_m, p) => ({ p }))
    const path = ref('/v1/a')
    const r = useCachedResource<{ p: string }>(() => path.value)
    await flushPromises()
    path.value = '/v1/b'
    await flushPromises()
    expect(r.data.value).toEqual({ p: '/v1/b' })
    path.value = '/v1/a'
    await nextTick()
    expect(r.data.value).toEqual({ p: '/v1/a' })
    await flushPromises()
    expect(apiMock).toHaveBeenCalledTimes(2)
  })

  it('同實例遇過的 path 被清除後重新查詢', async () => {
    apiMock.mockImplementation(async (_m, p) => ({ p, t: apiMock.mock.calls.length }))
    const path = ref('/v1/a')
    const r = useCachedResource<{ p: string; t: number }>(() => path.value)
    await flushPromises()
    path.value = '/v1/b'
    await flushPromises()
    clearQueryCache()
    path.value = '/v1/a'
    await flushPromises()
    expect(apiMock).toHaveBeenCalledTimes(3)
    expect(r.data.value?.t).toBe(3)
  })

  it('有快取的新實例：立即顯示並背景查詢，失敗時不設 error 且資料不變', async () => {
    apiMock.mockResolvedValueOnce({ n: 1 })
    useCachedResource(() => '/v1/a')
    await flushPromises()
    expect(peekCache('/v1/a')).toEqual({ n: 1 })

    apiMock.mockReset()
    apiMock.mockRejectedValue(new ApiError(500, 'x', '壞了'))
    const r = useCachedResource<{ n: number }>(() => '/v1/a')
    expect(r.data.value).toEqual({ n: 1 })
    expect(r.loading.value).toBe(false)
    await flushPromises()
    expect(apiMock).toHaveBeenCalledTimes(1)
    expect(r.error.value).toBeNull()
    expect(r.data.value).toEqual({ n: 1 })
  })

  it('背景查詢成功時更新資料', async () => {
    apiMock.mockResolvedValueOnce({ n: 1 })
    useCachedResource(() => '/v1/a')
    await flushPromises()
    apiMock.mockResolvedValueOnce({ n: 2 })
    const r = useCachedResource<{ n: number }>(() => '/v1/a')
    expect(r.data.value).toEqual({ n: 1 })
    await flushPromises()
    expect(r.data.value).toEqual({ n: 2 })
  })

  it('A 較慢、已切到 B：A 的結果不覆蓋 B', async () => {
    let resolveA!: (v: unknown) => void
    apiMock.mockImplementation((_m, p) =>
      p === '/v1/a' ? new Promise((r) => (resolveA = r)) : Promise.resolve({ p }),
    )
    const path = ref('/v1/a')
    const r = useCachedResource<{ p: string }>(() => path.value)
    await nextTick()
    path.value = '/v1/b'
    await flushPromises()
    expect(r.data.value).toEqual({ p: '/v1/b' })
    resolveA({ p: '/v1/a' })
    await flushPromises()
    expect(r.data.value).toEqual({ p: '/v1/b' })
    expect(r.loading.value).toBe(false)
  })

  it('reload 強制重新查詢，失敗時設 error', async () => {
    apiMock.mockResolvedValueOnce({ n: 1 })
    const r = useCachedResource<{ n: number }>(() => '/v1/a')
    await flushPromises()
    apiMock.mockResolvedValueOnce({ n: 2 })
    await r.reload()
    expect(r.data.value).toEqual({ n: 2 })
    expect(apiMock).toHaveBeenCalledTimes(2)
    apiMock.mockRejectedValueOnce(new ApiError(500, 'x', '壞了'))
    await r.reload()
    expect(r.error.value?.message).toBe('壞了')
    expect(r.data.value).toEqual({ n: 2 })
  })
})
