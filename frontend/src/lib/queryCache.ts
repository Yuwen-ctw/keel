import { api } from './api'
import { currentGeneration, deleteInflight, getInflight, peekCache, setInflight, writeQueryCache } from './queryStore'

export { clearQueryCache, peekCache } from './queryStore'

// 同一個鍵進行中時共用同一個 Promise；成功時寫入快取（期間若發生過清除則不寫入）。
// force 為 true 時略過進行中的請求，重新發出（供手動重新載入）。
function cachedFetch<T>(key: string, fetch: () => Promise<T>, force: boolean): Promise<T> {
  if (!force) {
    const existing = getInflight<T>(key)
    if (existing) return existing
  }
  const gen = currentGeneration()
  const p: Promise<T> = fetch()
    .then((value) => {
      // 只有目前登記的請求可寫入，被 force 取代的舊請求晚到時不覆蓋較新的資料
      if (getInflight(key) === p) writeQueryCache(key, value, gen)
      return value
    })
    .finally(() => deleteInflight(key, p))
  setInflight(key, p)
  return p
}

// GET 的快取鍵為 path 本身
export function cachedGet<T>(path: string, force = false): Promise<T> {
  return cachedFetch(path, () => api<T>('GET', path), force)
}

// 物件鍵排序後序列化，陣列保留順序；undefined 欄位與 JSON.stringify 一樣略過
function stableStringify(v: unknown): string {
  return JSON.stringify(v, (_k, val: unknown) => {
    if (val === null || typeof val !== 'object' || Array.isArray(val)) return val
    const o = val as Record<string, unknown>
    return Object.fromEntries(Object.keys(o).sort().map((k) => [k, o[k]]))
  })
}

// 唯讀的 POST 查詢（例如報表 pivot）的快取鍵：路徑加穩定序列化的 body
export function postKey(path: string, body: unknown): string {
  return `POST ${path} ${stableStringify(body)}`
}

// 唯讀 POST 查詢：以 readOnly 送出，不會清空快取
export function cachedPost<T>(path: string, body: unknown, force = false): Promise<T> {
  return cachedFetch(postKey(path, body), () => api<T>('POST', path, body, { readOnly: true }), force)
}

export function peekPost<T>(path: string, body: unknown): T | undefined {
  return peekCache<T>(postKey(path, body))
}
