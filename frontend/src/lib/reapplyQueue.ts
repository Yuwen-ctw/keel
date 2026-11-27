import { reactive } from 'vue'

// 食品修改後「是否把新的營養套用到過去紀錄」的全域詢問佇列。
// 任何頁面確認了食品修改都把食品加進來；詢問視窗（ReapplyPrompt，在 AppShell 掛載一次）依序逐一處理。
// 這樣即使確認後卡片已從畫面移除（待審核頁、批次確認），仍會詢問。

export const reapplyState = reactive<{ queue: string[]; current: string | null }>({ queue: [], current: null })

const waiters: { ids: Set<string>; resolve: () => void }[] = []

// requestReapply 把食品加入佇列（已在佇列或正在詢問的不重複加入），
// 回傳在這些食品都處理完時 resolve 的 Promise。
export function requestReapply(ids: readonly string[]): Promise<void> {
  for (const id of new Set(ids)) {
    if (id !== reapplyState.current && !reapplyState.queue.includes(id)) reapplyState.queue.push(id)
  }
  const pending = new Set(ids)
  if (pending.size === 0) return Promise.resolve()
  return new Promise((resolve) => waiters.push({ ids: pending, resolve }))
}

// takeNext 取出下一個要詢問的食品，沒有時為 null。
export function takeNext(): string | null {
  reapplyState.current = reapplyState.queue.shift() ?? null
  return reapplyState.current
}

// finishCurrent 標記目前的食品已處理完，resolve 只等它（或它是最後一個）的 Promise。
export function finishCurrent(): void {
  const id = reapplyState.current
  reapplyState.current = null
  if (id === null) return
  for (let i = waiters.length - 1; i >= 0; i--) {
    const w = waiters[i]
    w.ids.delete(id)
    if (w.ids.size === 0) {
      waiters.splice(i, 1)
      w.resolve()
    }
  }
}

// resetReapplyQueue 清空佇列與等待中的 Promise（登出或測試之間使用）；等待者一併 resolve。
export function resetReapplyQueue(): void {
  reapplyState.queue.splice(0)
  reapplyState.current = null
  for (const w of waiters.splice(0)) w.resolve()
}
