import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('./api', () => ({ api: vi.fn() }))
import { api } from './api'
import { cachedGet, cachedPost, clearQueryCache, peekCache, peekPost } from './queryCache'

const apiMock = vi.mocked(api)

describe('queryCache', () => {
  beforeEach(() => {
    apiMock.mockReset()
    clearQueryCache()
  })

  it('同 path 並行兩次只呼叫一次 api', async () => {
    apiMock.mockResolvedValue({ n: 1 })
    const [a, b] = await Promise.all([cachedGet('/v1/x'), cachedGet('/v1/x')])
    expect(apiMock).toHaveBeenCalledTimes(1)
    expect(apiMock).toHaveBeenCalledWith('GET', '/v1/x')
    expect(a).toEqual({ n: 1 })
    expect(b).toBe(a)
  })

  it('成功後寫入快取', async () => {
    apiMock.mockResolvedValue({ n: 2 })
    expect(peekCache('/v1/x')).toBeUndefined()
    await cachedGet('/v1/x')
    expect(peekCache('/v1/x')).toEqual({ n: 2 })
  })

  it('失敗不寫入，之後可重新查詢', async () => {
    apiMock.mockRejectedValueOnce(new Error('boom'))
    await expect(cachedGet('/v1/x')).rejects.toThrow('boom')
    expect(peekCache('/v1/x')).toBeUndefined()
    apiMock.mockResolvedValueOnce({ n: 3 })
    await cachedGet('/v1/x')
    expect(peekCache('/v1/x')).toEqual({ n: 3 })
  })

  it('請求進行中清除快取，完成後不寫入', async () => {
    let resolve!: (v: unknown) => void
    apiMock.mockReturnValue(new Promise((r) => (resolve = r)))
    const p = cachedGet('/v1/x')
    clearQueryCache()
    resolve({ n: 4 })
    await p
    expect(peekCache('/v1/x')).toBeUndefined()
  })

  it('清除後同 path 會重新發請求', async () => {
    let resolve!: (v: unknown) => void
    apiMock.mockReturnValueOnce(new Promise((r) => (resolve = r)))
    const p1 = cachedGet('/v1/x')
    clearQueryCache()
    apiMock.mockResolvedValueOnce({ n: 5 })
    await cachedGet('/v1/x')
    expect(apiMock).toHaveBeenCalledTimes(2)
    resolve({ n: 0 })
    await p1
    expect(peekCache('/v1/x')).toEqual({ n: 5 })
  })

  it('force 重新載入取代進行中的請求：舊請求晚到不覆蓋新資料', async () => {
    let resolve1!: (v: unknown) => void
    let resolve2!: (v: unknown) => void
    apiMock.mockReturnValueOnce(new Promise((r) => (resolve1 = r)))
    apiMock.mockReturnValueOnce(new Promise((r) => (resolve2 = r)))
    const p1 = cachedGet('/v1/x')
    const p2 = cachedGet('/v1/x', true)
    resolve2({ n: 2 })
    await p2
    resolve1({ n: 1 })
    await p1
    expect(peekCache('/v1/x')).toEqual({ n: 2 })
  })

  it('cachedPost：鍵與物件欄位順序無關，並行只呼叫一次，帶 readOnly', async () => {
    apiMock.mockResolvedValue({ n: 1 })
    await Promise.all([
      cachedPost('/v1/p', { from: 'a', to: 'b', rows: ['x'] }),
      cachedPost('/v1/p', { rows: ['x'], to: 'b', from: 'a' }),
    ])
    expect(apiMock).toHaveBeenCalledTimes(1)
    expect(apiMock).toHaveBeenCalledWith('POST', '/v1/p', { from: 'a', to: 'b', rows: ['x'] }, { readOnly: true })
    expect(peekPost('/v1/p', { to: 'b', rows: ['x'], from: 'a' })).toEqual({ n: 1 })
  })

  it('cachedPost：巢狀物件也不受欄位順序影響', async () => {
    apiMock.mockResolvedValue({ n: 1 })
    await cachedPost('/v1/p', { a: { x: 1, y: 2 } })
    expect(peekPost('/v1/p', { a: { y: 2, x: 1 } })).toEqual({ n: 1 })
  })

  it('cachedPost：陣列順序不同視為不同查詢', async () => {
    apiMock.mockResolvedValue({ n: 1 })
    await cachedPost('/v1/p', { ids: ['a', 'b'] })
    expect(peekPost('/v1/p', { ids: ['b', 'a'] })).toBeUndefined()
  })

  it('cachedPost：GET 與 POST 同路徑不互相命中', async () => {
    apiMock.mockResolvedValue({ n: 1 })
    await cachedPost('/v1/p', {})
    expect(peekCache('/v1/p')).toBeUndefined()
  })

  it('cachedPost：請求進行中清除快取，完成後不寫入', async () => {
    let resolve!: (v: unknown) => void
    apiMock.mockReturnValueOnce(new Promise((r) => (resolve = r)))
    const p = cachedPost('/v1/p', { a: 1 })
    clearQueryCache()
    resolve({ n: 9 })
    await p
    expect(peekPost('/v1/p', { a: 1 })).toBeUndefined()
  })

  it('cachedPost：force 略過進行中，被取代的舊請求晚到不覆蓋', async () => {
    let resolveOld!: (v: unknown) => void
    apiMock.mockReturnValueOnce(new Promise((r) => (resolveOld = r))).mockResolvedValueOnce({ v: 'new' })
    const old = cachedPost('/v1/p', { a: 1 })
    await cachedPost('/v1/p', { a: 1 }, true)
    resolveOld({ v: 'old' })
    await old
    expect(apiMock).toHaveBeenCalledTimes(2)
    expect(peekPost('/v1/p', { a: 1 })).toEqual({ v: 'new' })
  })
})
