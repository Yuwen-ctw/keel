import { effectScope, watch, type EffectScope } from 'vue'
import { api } from './api'
import { showError } from './notice'
import { useResource } from './useResource'

export interface Category {
  id: string
  kind: string
  name: string
  parent_id: string | null
  status: string
  merged_into: string | null
  currency?: 'TWD' | 'USD' | null
}
export interface Account {
  id: string
  name: string
  currency: string
  status: string
  type: string
  basket_mode?: string | null
}

// App 層快取：第一次使用時才載入，之後共用同一份
let cache: {
  expense: ReturnType<typeof useResource<Category[]>>
  income: ReturnType<typeof useResource<Category[]>>
  tag: ReturnType<typeof useResource<Category[]>>
  budget: ReturnType<typeof useResource<Category[]>>
  accounts: ReturnType<typeof useResource<Account[]>>
} | null = null
// 監看載入失敗的獨立 effect scope：不掛在呼叫 useCatalog 的元件上，resetCatalog 時才停止
let watchScope: EffectScope | null = null

// 回到前景、進入報表或紀錄頁時重新載入的最短間隔
export const CATALOG_REFRESH_MS = 30_000
// 上次載入（建立或重新載入）的時間；null 表示快取尚未建立
let lastLoad: number | null = null

export function useCatalog() {
  if (!cache) {
    lastLoad = Date.now()
    cache = {
      expense: useResource(async () => (await api<{ items: Category[] }>('GET', '/v1/categories?kind=expense')).items),
      income: useResource(async () => (await api<{ items: Category[] }>('GET', '/v1/categories?kind=income')).items),
      tag: useResource(async () => (await api<{ items: Category[] }>('GET', '/v1/categories?kind=tag')).items),
      budget: useResource(async () => (await api<{ items: Category[] }>('GET', '/v1/categories?kind=budget')).items),
      accounts: useResource(async () => (await api<{ items: Account[] }>('GET', '/v1/accounts')).items),
    }
    // 載入失敗且沒有可用的舊資料時以全域提示顯示一次；之後再呼叫 useCatalog、回到前景或進入報表時重新載入
    const resources = [cache.expense, cache.income, cache.tag, cache.budget, cache.accounts]
    watchScope = effectScope(true)
    watchScope.run(() => {
      for (const r of resources) {
        watch(r.error, (e) => {
          if (e && !r.data.value) showError(e)
        })
      }
    })
  }
  else for (const r of [cache.expense, cache.income, cache.tag, cache.budget, cache.accounts]) if (r.error.value) void r.reload()
  return cache
}

export function resetCatalog(): void {
  watchScope?.stop()
  watchScope = null
  cache = null
  lastLoad = null
}

// 讓快取跟上其他裝置或分頁的異動：快取不存在時建立；距離上次載入不到 30 秒則略過。
// 重新載入期間與失敗時保留舊資料（useResource 不清空 data）。
export function refreshCatalog(now: number = Date.now()): void {
  if (!cache) {
    useCatalog()
    lastLoad = now
    return
  }
  if (lastLoad !== null && now - lastLoad < CATALOG_REFRESH_MS) return
  lastLoad = now
  for (const r of [cache.expense, cache.income, cache.tag, cache.budget, cache.accounts]) void r.reload()
}

// App 回到前景時重新載入分類快取；未登入（例如在登入頁）時略過，避免發出沒有權杖的請求。
// 回傳移除監聽的函式。
export function initCatalogRefresh(doc: Document = document, signedIn: () => boolean = () => true): () => void {
  const onVisible = () => {
    if (doc.visibilityState === 'visible' && signedIn()) refreshCatalog()
  }
  doc.addEventListener('visibilitychange', onVisible)
  return () => doc.removeEventListener('visibilitychange', onVisible)
}

// 目錄載入失敗且沒有舊資料時，名稱顯示的缺值符號
export const CATALOG_FAILED = 'failed'

// 給 categoryLabel、tagName 的目錄清單（帳戶清單同樣適用）：載入中為 null，載入失敗且沒有舊資料為 CATALOG_FAILED
export type CatalogList = Category[] | null | undefined | typeof CATALOG_FAILED

export function catalogList<T = Category>(r: { data: { value: T[] | null }; error: { value: unknown } }): T[] | null | typeof CATALOG_FAILED {
  return r.data.value ?? (r.error.value ? CATALOG_FAILED : null)
}

// 「上層／子類」；沒有上層就只有名稱。目錄載入中為空字串、載入失敗為「—」，載入後找不到才是「未分類」
export function categoryLabel(list: CatalogList, id: string): string {
  if (list === CATALOG_FAILED) return '—'
  if (!list) return ''
  const c = list.find((x) => x.id === id)
  if (!c) return '未分類'
  const parent = c.parent_id ? list.find((x) => x.id === c.parent_id) : undefined
  return parent ? `${parent.name}／${c.name}` : c.name
}

// 標籤名稱：目錄載入中為空字串、載入失敗為「—」，載入後找不到時沿用 id
export function tagName(list: CatalogList, id: string): string {
  if (list === CATALOG_FAILED) return '—'
  if (!list) return ''
  return list.find((t) => t.id === id)?.name ?? id
}

// 設定頁異動分類或帳戶後呼叫，讓已載入的快取（草稿卡片的選項）保持最新
export function reloadCatalog(): void {
  if (!cache) return
  lastLoad = Date.now()
  for (const r of [cache.expense, cache.income, cache.tag, cache.budget, cache.accounts]) void r.reload()
}
