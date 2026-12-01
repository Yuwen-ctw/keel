import { computed, reactive } from 'vue'
import type { Message } from './chatTypes'
import { refreshDraftSummary } from './draftSummary'
import { bumpEvents } from './eventRevision'
import { sendMessage, type ChatEvent } from './sse'

// 對話回覆狀態：依對話 ID 保存，不隨 ChatView 卸載或換對話而中止，
// 使用者可以先去其他頁面，回來時接著看串流文字或已完成的回覆。

export interface ReplyState {
  sending: boolean
  streamingText: string
  // 這次回覆收到的 user／assistant 訊息；ChatView 重新讀取訊息清單後以 ID 合併，避免載入與串流交錯時遺失
  messages: Message[]
  errorText: string
  // 回覆失敗且沒有保存「回覆中斷」訊息時，失敗前已顯示的草稿
  errorEventIds: string[]
}

interface Entry {
  state: ReplyState
  ctrl: AbortController | null
  listeners: Set<(e: ChatEvent) => void>
}

const entries = reactive(new Map<string, Entry>())

function entry(convId: string): Entry {
  let e = entries.get(convId)
  if (!e) {
    entries.set(convId, {
      state: { sending: false, streamingText: '', messages: [], errorText: '', errorEventIds: [] },
      ctrl: null,
      listeners: new Set(),
    })
    e = entries.get(convId)!
  }
  return e
}

/** 對話的回覆狀態（reactive）；沒有回覆過時為空狀態。 */
export function replyState(convId: string): ReplyState {
  return entry(convId).state
}

/** 對話是否正在回覆；只讀取，不為沒有回覆過的對話建立狀態（列表逐筆判斷用）。 */
export function isReplying(convId: string): boolean {
  return entries.get(convId)?.state.sending ?? false
}

/** 任一對話正在回覆。 */
export const anyReplying = computed(() => [...entries.values()].some((e) => e.state.sending))

/** 訂閱對話的串流事件（狀態更新之後才通知）；回傳取消訂閱的函式。 */
export function subscribeReply(convId: string, fn: (e: ChatEvent) => void): () => void {
  const e = entry(convId)
  e.listeners.add(fn)
  return () => e.listeners.delete(fn)
}

function upsert(list: Message[], m: Message) {
  if (!list.some((x) => x.id === m.id)) list.push(m)
}

/**
 * 送出訊息並開始串流。串流開始前的錯誤（驗證、每日上限）reject，由呼叫端顯示並保留輸入；
 * 串流中的錯誤寫進 errorText。草稿卡片與草稿數量不論有沒有人在看都會更新。
 */
export async function startReply(
  convId: string,
  body: { text: string; attachment_ids: string[] },
  hooks: { onUser?: () => void; onFinish?: (e: ChatEvent) => void } = {},
): Promise<void> {
  const e = entry(convId)
  const s = e.state
  const ctrl = new AbortController()
  e.ctrl = ctrl
  s.sending = true
  s.streamingText = ''
  s.messages = []
  s.errorText = ''
  s.errorEventIds = []
  // 被 resetReplies 或之後的送出取代時，舊串流的事件與結束都不再影響狀態
  const current = () => e.ctrl === ctrl && entries.get(convId) === e

  const onEvent = (ev: ChatEvent) => {
    if (!current()) return
    switch (ev.type) {
      case 'user':
        upsert(s.messages, ev.message)
        hooks.onUser?.()
        break
      case 'delta':
        s.streamingText += ev.text
        break
      case 'done':
        s.streamingText = ''
        s.sending = false
        upsert(s.messages, ev.message)
        // 同一事件可能也出現在較早的訊息（AI 取代或捨棄草稿）：讓所有卡片重新讀取
        bumpEvents([...ev.event_ids, ...(ev.message.event_ids ?? [])])
        void refreshDraftSummary()
        hooks.onFinish?.(ev)
        break
      case 'error':
        s.streamingText = ''
        s.sending = false
        s.errorText = ev.error.message
        if (ev.message) upsert(s.messages, ev.message)
        else s.errorEventIds = ev.shown_event_ids
        bumpEvents([...ev.event_ids, ...(ev.message?.event_ids ?? [])])
        void refreshDraftSummary()
        hooks.onFinish?.(ev)
        break
    }
    for (const fn of [...e.listeners]) fn(ev)
  }

  try {
    await sendMessage(convId, body, onEvent, ctrl.signal)
  } catch (err) {
    if (ctrl.signal.aborted) return // 登出造成的中止，不顯示錯誤
    throw err
  } finally {
    if (current()) {
      s.sending = false
      s.streamingText = ''
      e.ctrl = null
    }
  }
}

/** 登出或換人登入：中止所有串流並清空狀態。 */
export function resetReplies(): void {
  for (const e of entries.values()) e.ctrl?.abort()
  entries.clear()
}
