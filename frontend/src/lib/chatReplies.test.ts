import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ChatEvent } from './sse'

// 每次 sendMessage 呼叫都留下 onEvent、signal 與結束用的 resolve／reject，由測試控制串流
type Call = {
  convId: string
  onEvent: (e: ChatEvent) => void
  signal: AbortSignal
  resolve: () => void
  reject: (e: unknown) => void
}
const calls: Call[] = []
vi.mock('./sse', () => ({
  sendMessage: (convId: string, _body: unknown, onEvent: (e: ChatEvent) => void, signal: AbortSignal) =>
    new Promise<void>((resolve, reject) => calls.push({ convId, onEvent, signal, resolve, reject })),
}))
const bumpEvents = vi.fn()
vi.mock('./eventRevision', () => ({ bumpEvents: (ids: string[]) => bumpEvents(ids) }))
const refreshDraftSummary = vi.fn(async () => {})
vi.mock('./draftSummary', () => ({ refreshDraftSummary: () => refreshDraftSummary() }))

import { anyReplying, isReplying, replyState, resetReplies, startReply, subscribeReply } from './chatReplies'

const msg = (id: string, role: string, event_ids: string[] = []) => ({
  id,
  conversation_id: 'c1',
  seq: 1,
  role,
  content: role,
  attachment_ids: [],
  event_ids,
  created_at: '2026-12-01T10:00:00Z',
})
const body = { text: '午餐 120', attachment_ids: [] }
const flush = () => new Promise((r) => setTimeout(r, 0))

beforeEach(() => {
  calls.length = 0
  bumpEvents.mockClear()
  refreshDraftSummary.mockClear()
})
afterEach(() => resetReplies())

describe('chatReplies', () => {
  it('delta 累加到 streamingText，done 後清空並推入 assistant 訊息', async () => {
    const p = startReply('c1', body)
    const s = replyState('c1')
    expect(s.sending).toBe(true)
    calls[0].onEvent({ type: 'user', message: msg('u1', 'user') as never })
    calls[0].onEvent({ type: 'delta', text: '好的' })
    calls[0].onEvent({ type: 'delta', text: '，已記錄' })
    expect(s.streamingText).toBe('好的，已記錄')
    calls[0].onEvent({ type: 'done', message: msg('a1', 'assistant', ['e1']) as never, event_ids: ['e2'] })
    calls[0].resolve()
    await p
    expect(s.streamingText).toBe('')
    expect(s.sending).toBe(false)
    expect(s.messages.map((m) => m.id)).toEqual(['u1', 'a1'])
  })

  it('沒有訂閱者時 done 仍呼叫 bumpEvents 與 refreshDraftSummary', async () => {
    const p = startReply('c1', body)
    calls[0].onEvent({ type: 'done', message: msg('a1', 'assistant', ['e1']) as never, event_ids: ['e2'] })
    calls[0].resolve()
    await p
    expect(bumpEvents).toHaveBeenCalledWith(['e2', 'e1'])
    expect(refreshDraftSummary).toHaveBeenCalled()
  })

  it('兩個對話同時回覆，狀態互不影響', () => {
    void startReply('c1', body)
    void startReply('c2', body)
    calls[0].onEvent({ type: 'delta', text: 'A' })
    calls[1].onEvent({ type: 'delta', text: 'B' })
    expect(replyState('c1').streamingText).toBe('A')
    expect(replyState('c2').streamingText).toBe('B')
    calls[1].onEvent({ type: 'done', message: msg('a2', 'assistant') as never, event_ids: [] })
    expect(replyState('c1').sending).toBe(true)
    expect(replyState('c2').sending).toBe(false)
  })

  it('串流開始前失敗：startReply reject、sending 回 false、errorText 不變', async () => {
    const p = startReply('c1', body)
    const err = new Error('每日上限')
    calls[0].reject(err)
    await expect(p).rejects.toBe(err)
    expect(replyState('c1').sending).toBe(false)
    expect(replyState('c1').errorText).toBe('')
  })

  it('error 沒有 message 時 errorEventIds 為 shown_event_ids，下次 startReply 清掉', async () => {
    const p = startReply('c1', body)
    calls[0].onEvent({
      type: 'error',
      error: { code: 'internal', message: 'AI 服務暫時無法回應' },
      event_ids: ['e1'],
      shown_event_ids: ['e1'],
    })
    calls[0].resolve()
    await p
    expect(replyState('c1').errorText).toBe('AI 服務暫時無法回應')
    expect(replyState('c1').errorEventIds).toEqual(['e1'])
    expect(bumpEvents).toHaveBeenCalledWith(['e1'])
    void startReply('c1', body)
    expect(replyState('c1').errorText).toBe('')
    expect(replyState('c1').errorEventIds).toEqual([])
  })

  it('anyReplying 在任一對話回覆中為 true，全部結束後為 false', async () => {
    expect(anyReplying.value).toBe(false)
    const p1 = startReply('c1', body)
    const p2 = startReply('c2', body)
    expect(anyReplying.value).toBe(true)
    calls[0].onEvent({ type: 'done', message: msg('a1', 'assistant') as never, event_ids: [] })
    calls[0].resolve()
    await p1
    expect(anyReplying.value).toBe(true)
    calls[1].resolve() // 串流沒有 done 就結束（sse 會先送 interrupted 錯誤；這裡直接結束）
    await p2
    expect(anyReplying.value).toBe(false)
  })

  it('isReplying 只讀取不建立狀態：回覆中為 true，其他對話與結束後為 false', async () => {
    expect(isReplying('c9')).toBe(false)
    const p = startReply('c1', body)
    expect(isReplying('c1')).toBe(true)
    expect(isReplying('c2')).toBe(false)
    calls[0].resolve()
    await p
    expect(isReplying('c1')).toBe(false)
  })

  it('subscribeReply 收到事件，取消後不再收到', () => {
    void startReply('c1', body)
    const seen: string[] = []
    const off = subscribeReply('c1', (e) => seen.push(e.type))
    calls[0].onEvent({ type: 'delta', text: 'x' })
    off()
    calls[0].onEvent({ type: 'delta', text: 'y' })
    expect(seen).toEqual(['delta'])
  })

  it('onUser 與 onFinish 在對應事件時呼叫', async () => {
    const onUser = vi.fn()
    const onFinish = vi.fn()
    const p = startReply('c1', body, { onUser, onFinish })
    calls[0].onEvent({ type: 'user', message: msg('u1', 'user') as never })
    expect(onUser).toHaveBeenCalledTimes(1)
    const done = { type: 'done' as const, message: msg('a1', 'assistant') as never, event_ids: [] }
    calls[0].onEvent(done)
    calls[0].resolve()
    await p
    expect(onFinish).toHaveBeenCalledWith(done)
  })

  it('resetReplies 中止後 fetch 的 AbortError 不往外丟', async () => {
    const p = startReply('c1', body)
    resetReplies()
    calls[0].reject(new DOMException('aborted', 'AbortError'))
    await expect(p).resolves.toBeUndefined()
  })

  it('resetReplies 中止進行中的 fetch 並清空狀態', async () => {
    const p = startReply('c1', body)
    calls[0].onEvent({ type: 'delta', text: 'x' })
    resetReplies()
    expect(calls[0].signal.aborted).toBe(true)
    expect(replyState('c1').sending).toBe(false)
    expect(replyState('c1').streamingText).toBe('')
    expect(anyReplying.value).toBe(false)
    calls[0].resolve()
    await p
    await flush()
    expect(replyState('c1').sending).toBe(false)
  })
})
