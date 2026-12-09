import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { CACHE_TIMEOUT_MS, precacheKey, respond } from './swRespond'

const origin = 'https://keel.example'
const manifest: Record<string, string> = {
  [`${origin}/index.html`]: `${origin}/index.html?__WB_REVISION__=1`,
  [`${origin}/assets/index-a.js`]: `${origin}/assets/index-a.js`,
}
const keyFor = (url: string) => manifest[new URL(url, origin + '/').href]
const req = (url: string, mode: RequestMode = 'cors', method = 'GET') => ({ url, mode, method })

describe('precacheKey', () => {
  it('導覽一律用 index.html 的快取鍵', () => {
    expect(precacheKey(req(`${origin}/overview?x=1`, 'navigate'), origin, keyFor)).toBe(manifest[`${origin}/index.html`])
    expect(precacheKey(req(`${origin}/api/v1/x`, 'navigate'), origin, keyFor)).toBe(manifest[`${origin}/index.html`])
  })

  it('清單裡的檔案用自己的快取鍵', () => {
    expect(precacheKey(req(`${origin}/assets/index-a.js`), origin, keyFor)).toBe(`${origin}/assets/index-a.js`)
  })

  it('不在清單、跨來源或非 GET 的請求不處理', () => {
    expect(precacheKey(req(`${origin}/api/v1/auth/config`), origin, keyFor)).toBeUndefined()
    expect(precacheKey(req('https://securetoken.googleapis.com/v1/token'), origin, keyFor)).toBeUndefined()
    expect(precacheKey(req(`${origin}/assets/index-a.js`, 'cors', 'POST'), origin, keyFor)).toBeUndefined()
    expect(precacheKey(req(`${origin}/x`, 'navigate', 'POST'), origin, keyFor)).toBeUndefined()
  })
})

describe('respond', () => {
  const request = { url: `${origin}/assets/index-a.js` } as Request
  const cached = new Response('cached')
  const network = new Response('network')

  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('快取命中時直接回傳，不走網路', async () => {
    const fetch = vi.fn(async () => network)
    const res = await respond(request, 'k', { match: async () => cached, fetch })
    expect(res).toBe(cached)
    expect(fetch).not.toHaveBeenCalled()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('快取超過 3 秒沒回應時改從網路取', async () => {
    const fetch = vi.fn(async () => network)
    const p = respond(request, 'k', { match: () => new Promise(() => {}), fetch })
    await vi.advanceTimersByTimeAsync(CACHE_TIMEOUT_MS - 1)
    expect(fetch).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(await p).toBe(network)
    expect(fetch).toHaveBeenCalledWith(request)
  })

  it('快取拋錯或查不到時改從網路取', async () => {
    const fetch = vi.fn(async () => network)
    expect(await respond(request, 'k', { match: () => Promise.reject(new Error('x')), fetch })).toBe(network)
    expect(await respond(request, 'k', { match: async () => undefined, fetch })).toBe(network)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('快取逾時後才回應時不影響結果', async () => {
    let late: (r: Response) => void = () => {}
    const fetch = vi.fn(async () => network)
    const p = respond(request, 'k', { match: () => new Promise((r) => (late = r)), fetch, timeoutMs: 10 })
    await vi.advanceTimersByTimeAsync(10)
    late(cached)
    expect(await p).toBe(network)
  })

  it('網路也失敗時拋出網路錯誤', async () => {
    const err = new TypeError('offline')
    const p = respond(request, 'k', {
      match: () => new Promise(() => {}),
      fetch: () => Promise.reject(err),
    })
    const assertion = expect(p).rejects.toBe(err)
    await vi.advanceTimersByTimeAsync(CACHE_TIMEOUT_MS)
    await assertion
  })
})
