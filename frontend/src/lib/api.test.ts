import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, api, setSignOutHandler, setTokenProvider, setUnauthorizedHandler, upload } from './api'
import { useCatalog } from './catalog'
import { clearQueryCache, peekCache } from './queryCache'
import { currentGeneration, writeQueryCache } from './queryStore'
import { draftSummary } from './draftSummary'
import { notice, showNotice } from './notice'

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('api', () => {
  const fetchMock = vi.fn()
  beforeEach(() => {
    localStorage.clear()
    fetchMock.mockReset()
    vi.stubGlobal('fetch', fetchMock)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    setUnauthorizedHandler(null)
    setTokenProvider(null)
    setSignOutHandler(null)
  })

  it('加上 /api 前綴與 Authorization', async () => {
    setTokenProvider(async () => 'tok-1')
    fetchMock.mockResolvedValue(jsonResponse(200, { user_id: 'u1' }))
    const res = await api<{ user_id: string }>('GET', '/v1/ping')
    expect(res.user_id).toBe('u1')
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/ping')
    expect(init.method).toBe('GET')
    expect(new Headers(init.headers).get('Authorization')).toBe('Bearer tok-1')
  })

  it('每次請求都重新取權杖', async () => {
    const tokens = ['a', 'b']
    setTokenProvider(async () => tokens.shift() ?? null)
    fetchMock.mockImplementation(async () => jsonResponse(200, {}))
    await api('GET', '/v1/ping')
    await api('GET', '/v1/ping')
    expect(new Headers(fetchMock.mock.calls[0][1].headers).get('Authorization')).toBe('Bearer a')
    expect(new Headers(fetchMock.mock.calls[1][1].headers).get('Authorization')).toBe('Bearer b')
  })

  it('沒有權杖時不帶 Authorization', async () => {
    setTokenProvider(async () => null)
    fetchMock.mockResolvedValue(jsonResponse(200, {}))
    await api('GET', '/v1/ping')
    expect(new Headers(fetchMock.mock.calls[0][1].headers).get('Authorization')).toBeNull()
  })

  it('取權杖失敗時視同未登入：不帶 Authorization 仍送出請求', async () => {
    setTokenProvider(async () => {
      throw new Error('token refresh failed')
    })
    fetchMock.mockResolvedValue(jsonResponse(200, {}))
    await api('GET', '/v1/ping')
    expect(new Headers(fetchMock.mock.calls[0][1].headers).get('Authorization')).toBeNull()
  })

  it('403 forbidden 時登出並導向登入頁', async () => {
    const signOut = vi.fn(async () => {})
    const handler = vi.fn()
    setSignOutHandler(signOut)
    setUnauthorizedHandler(handler)
    fetchMock.mockResolvedValue(
      jsonResponse(403, { error: { code: 'forbidden', message: '此 Google 帳號沒有使用權限' } }),
    )
    const err = (await api('GET', '/v1/ping').catch((e: ApiError) => e)) as ApiError
    expect(err.status).toBe(403)
    expect(signOut).toHaveBeenCalledTimes(1)
    await vi.waitFor(() => expect(handler).toHaveBeenCalledWith('forbidden'))
  })

  it('403 但 code 不是 forbidden 時不登出', async () => {
    const signOut = vi.fn(async () => {})
    const handler = vi.fn()
    setSignOutHandler(signOut)
    setUnauthorizedHandler(handler)
    fetchMock.mockResolvedValue(jsonResponse(403, { error: { code: 'other', message: 'x' } }))
    await api('GET', '/v1/ping').catch(() => undefined)
    expect(signOut).not.toHaveBeenCalled()
    expect(handler).not.toHaveBeenCalled()
  })

  it('以 JSON 送出 body', async () => {
    setTokenProvider(async () => 'tok-1')
    fetchMock.mockResolvedValue(jsonResponse(200, {}))
    await api('POST', '/v1/conversations', { title: 'x' })
    const [, init] = fetchMock.mock.calls[0]
    expect(init.body).toBe('{"title":"x"}')
    expect(new Headers(init.headers).get('Content-Type')).toBe('application/json')
  })

  it('204 回傳 undefined', async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204 }))
    await expect(api('DELETE', '/v1/events/1')).resolves.toBeUndefined()
  })

  it('非 2xx 丟 ApiError 帶 code、field、status', async () => {
    fetchMock.mockResolvedValue(
      jsonResponse(400, { error: { code: 'invalid', message: '金額不正確', field: 'amount' } }),
    )
    const err = await api('POST', '/v1/events', {}).catch((e: ApiError) => e) as ApiError
    expect(err).toBeInstanceOf(ApiError)
    expect(err.code).toBe('invalid')
    expect(err.field).toBe('amount')
    expect(err.status).toBe(400)
    expect(err.message).toBe('金額不正確')
  })

  it('回應不是 JSON 時仍丟 ApiError', async () => {
    fetchMock.mockResolvedValue(new Response('bad gateway', { status: 502 }))
    const err = await api('GET', '/v1/ping').catch((e: ApiError) => e) as ApiError
    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(502)
  })

  it('帶權杖的請求收到 401：登出並呼叫未授權處理器（導向 /login）', async () => {
    setTokenProvider(async () => 'tok-1')
    const signOut = vi.fn(async () => {})
    const handler = vi.fn()
    setSignOutHandler(signOut)
    setUnauthorizedHandler(handler)
    fetchMock.mockResolvedValue(
      jsonResponse(401, { error: { code: 'unauthorized', message: '請先登入' } }),
    )
    const err = await api('GET', '/v1/ping').catch((e: ApiError) => e) as ApiError
    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(401)
    expect(signOut).toHaveBeenCalledTimes(1)
    await vi.waitFor(() => expect(handler).toHaveBeenCalledTimes(1))
    expect(handler).toHaveBeenCalledWith(undefined)
  })

  it('登出完成後才導向（讓路由守衛看到已登出）', async () => {
    setTokenProvider(async () => 'tok-1')
    let finish!: () => void
    setSignOutHandler(() => new Promise<void>((r) => (finish = r)))
    const handler = vi.fn()
    setUnauthorizedHandler(handler)
    fetchMock.mockResolvedValue(jsonResponse(403, { error: { code: 'forbidden', message: 'x' } }))
    await api('GET', '/v1/ping').catch(() => undefined)
    await new Promise((r) => setTimeout(r, 10))
    expect(handler).not.toHaveBeenCalled()
    finish()
    await vi.waitFor(() => expect(handler).toHaveBeenCalledWith('forbidden'))
  })

  it('登出失敗仍會導向', async () => {
    setTokenProvider(async () => 'tok-1')
    setSignOutHandler(async () => {
      throw new Error('signOut failed')
    })
    const handler = vi.fn()
    setUnauthorizedHandler(handler)
    fetchMock.mockResolvedValue(jsonResponse(401, { error: { code: 'unauthorized', message: 'x' } }))
    await api('GET', '/v1/ping').catch(() => undefined)
    await vi.waitFor(() => expect(handler).toHaveBeenCalledTimes(1))
  })

  it('不在 /login 時沒帶權杖的 401 也登出並導向（取權杖一直失敗時不會卡在 /login 與 /chat 間）', async () => {
    setTokenProvider(async () => null)
    const signOut = vi.fn(async () => {})
    const handler = vi.fn()
    setSignOutHandler(signOut)
    setUnauthorizedHandler(handler)
    fetchMock.mockResolvedValue(jsonResponse(401, { error: { code: 'unauthorized', message: '未授權' } }))
    history.replaceState(null, '', '/chat')
    try {
      const err = (await api('GET', '/v1/drafts/summary').catch((e: ApiError) => e)) as ApiError
      expect(err.status).toBe(401)
      expect(signOut).toHaveBeenCalledTimes(1)
      await vi.waitFor(() => expect(handler).toHaveBeenCalledTimes(1))
    } finally {
      history.replaceState(null, '', '/')
    }
  })

  it('已在 /login 時沒帶權杖的 401 不登出也不導向（避免打斷帶 #id_token 的初始導覽）', async () => {
    history.replaceState(null, '', '/login')
    try {
      setTokenProvider(async () => null)
      const signOut = vi.fn(async () => {})
      const handler = vi.fn()
      setSignOutHandler(signOut)
      setUnauthorizedHandler(handler)
      fetchMock.mockResolvedValue(jsonResponse(401, { error: { code: 'unauthorized', message: '未授權' } }))
      await api('GET', '/v1/ping').catch(() => undefined)
      await new Promise((r) => setTimeout(r, 10))
      expect(signOut).not.toHaveBeenCalled()
      expect(handler).not.toHaveBeenCalled()
    } finally {
      history.replaceState(null, '', '/')
    }
  })

  it('401 清掉上一位使用者的快取：分類／帳戶、草稿摘要、全域提示', async () => {
    setTokenProvider(async () => 'tok-1')
    setSignOutHandler(vi.fn(async () => {}))
    setUnauthorizedHandler(vi.fn())
    fetchMock.mockImplementation(async () => jsonResponse(200, { items: [] }))
    const before = useCatalog()
    draftSummary.value = { count: 2, expense_totals: [{ currency: 'TWD', amount: '300' }] }
    showNotice('舊的錯誤')
    fetchMock.mockImplementation(async () => jsonResponse(401, { error: { code: 'unauthorized', message: '請先登入' } }))
    await api('GET', '/v1/ping').catch(() => undefined)
    await vi.waitFor(() => expect(draftSummary.value).toBeNull())
    expect(notice.value).toBeNull()
    fetchMock.mockImplementation(async () => jsonResponse(200, { items: [] }))
    expect(useCatalog()).not.toBe(before)
  })

  it('2xx 但內容不是 JSON：丟中文訊息的 ApiError', async () => {
    fetchMock.mockResolvedValue(new Response('<html>oops</html>', { status: 200 }))
    const err = (await api('GET', '/v1/ping').catch((e: ApiError) => e)) as ApiError
    expect(err).toBeInstanceOf(ApiError)
    expect(err.message).toBe('伺服器回應格式錯誤')
  })

  it('upload 以 multipart 欄位 file 送出，不手動設定 Content-Type', async () => {
    setTokenProvider(async () => 'tok-1')
    fetchMock.mockResolvedValue(jsonResponse(200, { id: 'a1' }))
    const file = new File(['x'], 'a.png', { type: 'image/png' })
    await upload('/v1/attachments', file)
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/attachments')
    expect(init.body).toBeInstanceOf(FormData)
    expect((init.body as FormData).get('file')).toBeInstanceOf(File)
    expect(new Headers(init.headers).get('Content-Type')).toBeNull()
    expect(new Headers(init.headers).get('Authorization')).toBe('Bearer tok-1')
  })
})

describe('api 清除查詢快取', () => {
  const fetchMock = vi.fn()
  beforeEach(() => {
    fetchMock.mockReset()
    vi.stubGlobal('fetch', fetchMock)
    clearQueryCache()
    writeQueryCache('/v1/cached', { n: 1 }, currentGeneration())
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    setUnauthorizedHandler(null)
    clearQueryCache()
  })

  it('POST 成功後清空', async () => {
    fetchMock.mockResolvedValue(jsonResponse(200, {}))
    await api('POST', '/v1/x', {})
    expect(peekCache('/v1/cached')).toBeUndefined()
  })

  it('readOnly 的 POST 成功後不清空，一般 POST 仍清空', async () => {
    fetchMock.mockImplementation(async () => jsonResponse(200, {}))
    await api('POST', '/v1/reports/pivot', {}, { readOnly: true })
    expect(peekCache('/v1/cached')).toEqual({ n: 1 })
    await api('POST', '/v1/x', {})
    expect(peekCache('/v1/cached')).toBeUndefined()
  })

  it('GET 不清', async () => {
    fetchMock.mockResolvedValue(jsonResponse(200, {}))
    await api('GET', '/v1/x')
    expect(peekCache('/v1/cached')).toEqual({ n: 1 })
  })

  it('POST 失敗不清', async () => {
    setUnauthorizedHandler(() => {})
    fetchMock.mockResolvedValue(jsonResponse(500, { error: { code: 'internal', message: 'x' } }))
    await expect(api('POST', '/v1/x', {})).rejects.toBeInstanceOf(ApiError)
    expect(peekCache('/v1/cached')).toEqual({ n: 1 })
  })

  it('upload 成功後清空', async () => {
    fetchMock.mockResolvedValue(jsonResponse(200, {}))
    await upload('/v1/x', new File(['a'], 'a.txt'))
    expect(peekCache('/v1/cached')).toBeUndefined()
  })
})
