import { ApiError, apiStream } from './api'
import { clearQueryCache } from './queryStore'
import type { Message } from './chatTypes'

export type ChatEvent =
  | { type: 'user'; message: Message }
  | { type: 'delta'; text: string }
  | { type: 'done'; message: Message; event_ids: string[] }
  | { type: 'error'; error: { code: string; message: string }; event_ids: string[]; shown_event_ids: string[]; message?: Message }

const INTERRUPTED = '連線中斷，請重新整理查看結果'

function interrupted(): ChatEvent {
  return { type: 'error', error: { code: 'interrupted', message: INTERRUPTED }, event_ids: [], shown_event_ids: [] }
}

// 把一個事件區塊（已去除結尾空行）轉成 ChatEvent；無法辨識時回傳 null
function parseBlock(block: string): ChatEvent | null {
  let name = ''
  const data: string[] = []
  for (const line of block.split('\n')) {
    if (line === '' || line.startsWith(':')) continue
    const i = line.indexOf(':')
    const field = i === -1 ? line : line.slice(0, i)
    let value = i === -1 ? '' : line.slice(i + 1)
    if (value.startsWith(' ')) value = value.slice(1)
    if (field === 'event') name = value
    else if (field === 'data') data.push(value)
  }
  if (!name || data.length === 0) return null
  let d: Record<string, unknown>
  try {
    d = JSON.parse(data.join('\n'))
  } catch {
    return null
  }
  switch (name) {
    case 'user':
      return { type: 'user', message: d.message as Message }
    case 'delta':
      return { type: 'delta', text: String(d.text ?? '') }
    case 'done':
      return { type: 'done', message: d.message as Message, event_ids: (d.event_ids as string[]) ?? [] }
    case 'error':
      return {
        type: 'error',
        error: (d.error as { code: string; message: string }) ?? { code: 'internal', message: INTERRUPTED },
        event_ids: (d.event_ids as string[]) ?? [],
        shown_event_ids: (d.shown_event_ids as string[]) ?? [],
        message: d.message as Message | undefined,
      }
    default:
      return null
  }
}

// 以 fetch 讀 text/event-stream（要 POST 與 Bearer，不能用 EventSource）。
// 串流開始前的錯誤丟 ApiError；連線中斷視為 error 事件。
export async function sendMessage(
  convId: string,
  body: { text: string; attachment_ids: string[] },
  onEvent: (e: ChatEvent) => void,
  signal?: AbortSignal,
): Promise<void> {
  try {
    await consumeStream(convId, body, onEvent, signal)
  } finally {
    // 對話可能已寫入資料（草稿、紀錄），串流結束（成功、失敗、中斷）都清空查詢快取
    clearQueryCache()
  }
}

async function consumeStream(
  convId: string,
  body: { text: string; attachment_ids: string[] },
  onEvent: (e: ChatEvent) => void,
  signal?: AbortSignal,
): Promise<void> {
  const res = await apiStream(`/v1/conversations/${encodeURIComponent(convId)}/messages`, body, signal)
  if (!(res.headers.get('Content-Type') ?? '').includes('text/event-stream') || !res.body) {
    throw new ApiError(res.status, 'internal', '回應格式不正確，請稍後再試')
  }

  const reader = res.body.getReader()
  const decoder = new TextDecoder('utf-8')
  let buf = ''
  let terminated = false

  const emit = (e: ChatEvent) => {
    if (e.type === 'done' || e.type === 'error') terminated = true
    onEvent(e)
  }
  // 取出 buf 內所有完整事件區塊；final 時連同未以空行結尾的殘餘一起處理
  const drain = (final: boolean) => {
    buf = buf.replace(/\r\n/g, '\n')
    // 結尾單獨的 \r 可能是被切開的 \r\n，先保留
    const keep = !final && buf.endsWith('\r') ? '\r' : ''
    if (keep) buf = buf.slice(0, -1)
    buf = buf.replace(/\r/g, '\n')
    let idx: number
    while ((idx = buf.indexOf('\n\n')) !== -1) {
      const ev = parseBlock(buf.slice(0, idx))
      buf = buf.slice(idx + 2)
      if (ev) emit(ev)
    }
    if (final && buf.trim() !== '') {
      const ev = parseBlock(buf)
      if (ev) emit(ev)
      buf = ''
    }
    buf += keep
  }

  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      buf += decoder.decode(value, { stream: true })
      drain(false)
    }
    buf += decoder.decode()
    drain(true)
  } catch (err) {
    if (signal?.aborted) return
    if (!terminated) emit(interrupted())
    return
  }
  if (!terminated && !signal?.aborted) emit(interrupted())
}
