import { afterEach, describe, expect, it, vi } from 'vitest'

// 模擬清除使用者快取的分包（./session）載入失敗：例如部署後舊頁面要的檔案已不存在。
vi.mock('./session', () => {
  throw new TypeError('Failed to fetch dynamically imported module: /assets/session-old.js')
})

import { ApiError, api, setSignOutHandler, setTokenProvider, setUnauthorizedHandler } from './api'

describe('401 時清除快取的分包載入失敗', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    setUnauthorizedHandler(null)
    setTokenProvider(null)
    setSignOutHandler(null)
  })

  it('整頁導向登入頁，讓記憶體中上一位使用者的資料一併清掉', async () => {
    const assign = vi.fn()
    vi.stubGlobal('location', { pathname: '/chat', origin: 'http://localhost', assign })
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'x' } }), { status: 401 })),
    )
    setTokenProvider(async () => 'tok')
    setSignOutHandler(async () => {})
    setUnauthorizedHandler(vi.fn())
    const err = (await api('GET', '/v1/ping').catch((e: ApiError) => e)) as ApiError
    expect(err.status).toBe(401)
    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith('/login'))
  })
})
