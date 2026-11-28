import type { Message } from './chatTypes'

// 事件 id → 最後引用它的訊息 id。
// 修改草稿會沿用同一個事件 id，多則訊息可能引用同一事件；卡片只顯示在最後一則。
export function lastOccurrence(messages: Message[]): Map<string, string> {
  const owner = new Map<string, string>()
  for (const m of messages) {
    for (const id of m.event_ids ?? []) owner.set(id, m.id)
  }
  return owner
}
