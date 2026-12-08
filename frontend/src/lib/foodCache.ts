import { reactive } from 'vue'
import { getFood, type Food } from './diet'

// 食品讀取快取：卡片的項目列與差異共用，同一個 ID 只請求一次。
// Map 為 reactive，讀取完成時用到 cachedFood 的畫面會自動更新。
// 值：Food = 已讀到；null = 讀取失敗；沒有該鍵（undefined）= 尚未讀取或讀取中。
const cache = reactive(new Map<string, Food | null>())
const pending = new Map<string, Promise<Food | null>>()

export function cachedFood(id: string): Food | null | undefined {
  return cache.get(id)
}

// 讀取食品；失敗回 null（並記住，不重試）
export function loadFood(id: string): Promise<Food | null> {
  const hit = cache.get(id)
  if (hit !== undefined) return Promise.resolve(hit)
  const inflight = pending.get(id)
  if (inflight) return inflight
  const p = getFood(id)
    .catch(() => null)
    .then((f) => {
      cache.set(id, f)
      pending.delete(id)
      return f
    })
  pending.set(id, p)
  return p
}

// 記下已取得的食品（例如搜尋結果的完整內容）：之後依 ID 讀取時直接使用，不再請求
export function rememberFood(f: Food): void {
  cache.set(f.id, f)
}
