// 查詢快取的儲存層：不 import api.ts，讓 api.ts 可以直接匯入 clearQueryCache 而不造成循環匯入。
// 一般使用請從 queryCache.ts 匯入。

const data = new Map<string, unknown>()
const inflight = new Map<string, Promise<unknown>>()
let generation = 0

export function peekCache<T>(path: string): T | undefined {
  return data.get(path) as T | undefined
}

// 清空資料與進行中的對照表，並遞增世代號：清除前發出的請求完成後不再寫入
export function clearQueryCache(): void {
  data.clear()
  inflight.clear()
  generation++
}

export function currentGeneration(): number {
  return generation
}

export function getInflight<T>(path: string): Promise<T> | undefined {
  return inflight.get(path) as Promise<T> | undefined
}

export function setInflight(path: string, p: Promise<unknown>): void {
  inflight.set(path, p)
}

// 只在該請求仍是登記中的那一個時移除，避免誤刪清除後新發出的同 path 請求
export function deleteInflight(path: string, p: Promise<unknown>): void {
  if (inflight.get(path) === p) inflight.delete(path)
}

// 僅在世代未變時寫入
export function writeQueryCache(path: string, value: unknown, gen: number = generation): void {
  if (gen === generation) data.set(path, value)
}
