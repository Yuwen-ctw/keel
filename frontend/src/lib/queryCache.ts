import { api } from './api'
import { currentGeneration, deleteInflight, getInflight, setInflight, writeQueryCache } from './queryStore'

export { clearQueryCache, peekCache } from './queryStore'

// 同一個 path 進行中時共用同一個 Promise；成功時寫入快取（期間若發生過清除則不寫入）。
// force 為 true 時略過進行中的請求，重新發出（供手動重新載入）。
export function cachedGet<T>(path: string, force = false): Promise<T> {
  if (!force) {
    const existing = getInflight<T>(path)
    if (existing) return existing
  }
  const gen = currentGeneration()
  const p: Promise<T> = api<T>('GET', path)
    .then((value) => {
      // 只有目前登記的請求可寫入，被 force 取代的舊請求晚到時不覆蓋較新的資料
      if (getInflight(path) === p) writeQueryCache(path, value, gen)
      return value
    })
    .finally(() => deleteInflight(path, p))
  setInflight(path, p)
  return p
}
