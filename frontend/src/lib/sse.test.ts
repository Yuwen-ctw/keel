import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, setTokenProvider } from './api'
import { sendMessage, type ChatEvent } from './sse'
import { peekCache } from './queryCache'
import { currentGeneration, writeQueryCache } from './queryStore'

const enc = new TextEncoder()

function streamOf(chunks: string[], failAfter = false): Response {
  let i = 0
  const body = new ReadableStream<Uint8Array>({
    pull(ctrl) {
      if (i < chunks.length) {
        ctrl.enqueue(enc.encode(chunks[i++]))
      } else if (failAfter) {
        ctrl.error(new Error('network down'))
      } else {
        ctrl.close()
      }
    },
  })
  return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
}

const msg = (id: string, role: string, content: string) => ({ id, role, content, event_ids: [], attachment_ids: [] })

describe('sendMessage', () => {
  const fetchMock = vi.fn()
  beforeEach(() => {
    fetchMock.mockReset()
    setTokenProvider(async () => 'tok-1')
    vi.stubGlobal('fetch', fetchMock)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    setTokenProvider(null)
  })

  async function run(): Promise<ChatEvent[]> {
    const events: ChatEvent[] = []
    await sendMessage('c1', { text: 'hi', attachment_ids: [] }, (e) => events.push(e))
    return events
  }

  it('串流結束（成功或中斷）都清空查詢快取', async () => {
    writeQueryCache('/v1/cached', { n: 1 }, currentGeneration())
    const done = `event: done\ndata: ${JSON.stringify({ message: msg('m2', 'assistant', 'ok'), event_ids: [] })}\n\n`
    fetchMock.mockResolvedValueOnce(streamOf([done]))
    await run()
    expect(peekCache('/v1/cached')).toBeUndefined()
    writeQueryCache('/v1/cached', { n: 1 }, currentGeneration())
    fetchMock.mockResolvedValueOnce(streamOf(['event: delta\ndata: {"text":"a"}\n\n'], true))
    await run()
    expect(peekCache('/v1/cached')).toBeUndefined()
  })

  it('事件跨 chunk 切開仍依序收到 user、delta×2、done（CRLF 與註解行）', async () => {
    const full =
      `event: user\r\ndata: ${JSON.stringify({ message: msg('m1', 'user', 'hi') })}\r\n\r\n` +
      ': keep-alive\n\n' +
      `event: delta\ndata: {"text":"你"}\n\n` +
      `event: delta\ndata: {"text":"好"}\n\n` +
      `event: done\ndata: ${JSON.stringify({ message: msg('m2', 'assistant', '你好'), event_ids: ['e1'] })}\n\n`
    const chunks: string[] = []
    for (let i = 0; i < full.length; i += 7) chunks.push(full.slice(i, i + 7))
    fetchMock.mockResolvedValue(streamOf(chunks))
    const events = await run()
    expect(events.map((e) => e.type)).toEqual(['user', 'delta', 'delta', 'done'])
    expect((events[1] as { text: string }).text).toBe('你')
    const done = events[3] as Extract<ChatEvent, { type: 'done' }>
    expect(done.event_ids).toEqual(['e1'])
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/conversations/c1/messages')
    expect(init.method).toBe('POST')
    expect(new Headers(init.headers).get('Authorization')).toBe('Bearer tok-1')
    expect(JSON.parse(init.body)).toEqual({ text: 'hi', attachment_ids: [] })
  })

  it('多行 data 以換行串接', async () => {
    fetchMock.mockResolvedValue(streamOf(['event: delta\ndata: {"text":\ndata: "a"}\n\n']))
    const events = await run()
    expect(events[0]).toEqual({ type: 'delta', text: 'a' })
  })

  it('error 事件帶 event_ids 與 message', async () => {
    const data = {
      error: { code: 'internal', message: '暫時無法回應' },
      event_ids: ['e1', 'e2'],
      message: msg('m3', 'assistant', '回覆中斷'),
    }
    fetchMock.mockResolvedValue(streamOf([`event: error\ndata: ${JSON.stringify(data)}\n\n`]))
    const events = await run()
    expect(events).toHaveLength(1)
    const e = events[0] as Extract<ChatEvent, { type: 'error' }>
    expect(e.type).toBe('error')
    expect(e.event_ids).toEqual(['e1', 'e2'])
    expect(e.message?.id).toBe('m3')
  })

  it('error 事件解析 shown_event_ids，缺少時為空陣列', async () => {
    const withShown = { error: { code: 'internal', message: 'x' }, event_ids: ['e1', 'e2'], shown_event_ids: ['e2'] }
    fetchMock.mockResolvedValueOnce(streamOf([`event: error\ndata: ${JSON.stringify(withShown)}\n\n`]))
    const a = (await run())[0] as Extract<ChatEvent, { type: 'error' }>
    expect(a.shown_event_ids).toEqual(['e2'])

    const without = { error: { code: 'internal', message: 'x' }, event_ids: ['e1'] }
    fetchMock.mockResolvedValueOnce(streamOf([`event: error\ndata: ${JSON.stringify(without)}\n\n`]))
    const b = (await run())[0] as Extract<ChatEvent, { type: 'error' }>
    expect(b.shown_event_ids).toEqual([])
  })

  it('中途 reader 拋錯 → 收到 error 事件', async () => {
    fetchMock.mockResolvedValue(streamOf(['event: delta\ndata: {"text":"a"}\n\n'], true))
    const events = await run()
    expect(events.map((e) => e.type)).toEqual(['delta', 'error'])
    const e = events[1] as Extract<ChatEvent, { type: 'error' }>
    expect(e.error.message).toBe('連線中斷，請重新整理查看結果')
    expect(e.event_ids).toEqual([])
  })

  it('串流結束卻沒有 done/error → 視為中斷', async () => {
    fetchMock.mockResolvedValue(streamOf(['event: delta\ndata: {"text":"a"}\n\n']))
    const events = await run()
    expect(events[events.length - 1].type).toBe('error')
  })

  it('串流前的 JSON 錯誤丟 ApiError', async () => {
    fetchMock.mockImplementation(
      async () =>
        new Response(JSON.stringify({ error: { code: 'invalid', message: '內容不可為空', field: 'text' } }), {
          status: 400,
          headers: { 'Content-Type': 'application/json' },
        }),
    )
    await expect(run()).rejects.toMatchObject({ name: 'ApiError', code: 'invalid', status: 400 })
    await expect(run()).rejects.toBeInstanceOf(ApiError)
  })

  it('每日 AI 用量已達上限（429）丟出帶後端訊息的 ApiError', async () => {
    fetchMock.mockImplementation(
      async () =>
        new Response(
          JSON.stringify({ error: { code: 'rate_limited', message: '今日 AI 用量已達上限，明天 00:00 重置' } }),
          { status: 429, headers: { 'Content-Type': 'application/json', 'Retry-After': '3600' } },
        ),
    )
    await expect(run()).rejects.toMatchObject({
      code: 'rate_limited',
      status: 429,
      message: '今日 AI 用量已達上限，明天 00:00 重置',
    })
  })

  it('對話 ID 以 encodeURIComponent 放進網址', async () => {
    fetchMock.mockResolvedValue(streamOf(['event: done\ndata: {"message":{},"event_ids":[]}\n\n']))
    await sendMessage('a/../b?x#y', { text: 'hi', attachment_ids: [] }, () => {})
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/conversations/a%2F..%2Fb%3Fx%23y/messages')
  })

  it('串流開始前失敗（ApiError）也清空查詢快取', async () => {
    writeQueryCache('/v1/cached', { n: 1 }, currentGeneration())
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ error: { code: 'invalid', message: 'x' } }), {
        status: 400,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    await expect(run()).rejects.toBeInstanceOf(ApiError)
    expect(peekCache('/v1/cached')).toBeUndefined()
  })

  it('中斷（abort）也清空查詢快取', async () => {
    writeQueryCache('/v1/cached', { n: 1 }, currentGeneration())
    const ac = new AbortController()
    fetchMock.mockImplementationOnce(async () => {
      ac.abort()
      throw new DOMException('aborted', 'AbortError')
    })
    await expect(sendMessage('c1', { text: 'hi', attachment_ids: [] }, () => {}, ac.signal)).rejects.toBeDefined()
    expect(peekCache('/v1/cached')).toBeUndefined()
  })
})
