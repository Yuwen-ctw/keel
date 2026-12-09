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

// 讀取食品；失敗回 null 並記住。retryFailed：先前失敗的重新讀取（例如卡片重新讀取事件時），讀到的不重讀
export function loadFood(id: string, opts: { retryFailed?: boolean } = {}): Promise<Food | null> {
  const hit = cache.get(id)
  if (hit !== undefined && !(hit === null && opts.retryFailed)) return Promise.resolve(hit)
  const inflight = pending.get(id)
  if (inflight) return inflight
  const p = getFood(id)
    .catch(() => null)
    .then((f) => {
      // 讀取中被 forgetFoods 清除（或已換成新的請求）時，結果是舊內容，不寫回快取
      if (pending.get(id) === p) {
        cache.set(id, f)
        pending.delete(id)
      }
      return f
    })
  pending.set(id, p)
  return p
}

// 記下已取得的食品（例如搜尋結果的完整內容）：之後依 ID 讀取時直接使用，不再請求
export function rememberFood(f: Food): void {
  cache.set(f.id, f)
}

// 食品內容已變更（例如設定變更確認了修改食品）：清除快取與讀取中的請求，之後讀取取得新內容
export function forgetFoods(ids: string[]): void {
  for (const id of ids) {
    cache.delete(id)
    pending.delete(id)
  }
}
