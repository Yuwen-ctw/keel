import { api } from './api'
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
}

// App 層快取：第一次使用時才載入，之後共用同一份
let cache: {
  expense: ReturnType<typeof useResource<Category[]>>
  income: ReturnType<typeof useResource<Category[]>>
  tag: ReturnType<typeof useResource<Category[]>>
  budget: ReturnType<typeof useResource<Category[]>>
  accounts: ReturnType<typeof useResource<Account[]>>
} | null = null

export function useCatalog() {
  if (!cache) {
    cache = {
      expense: useResource(async () => (await api<{ items: Category[] }>('GET', '/v1/categories?kind=expense')).items),
      income: useResource(async () => (await api<{ items: Category[] }>('GET', '/v1/categories?kind=income')).items),
      tag: useResource(async () => (await api<{ items: Category[] }>('GET', '/v1/categories?kind=tag')).items),
      budget: useResource(async () => (await api<{ items: Category[] }>('GET', '/v1/categories?kind=budget')).items),
      accounts: useResource(async () => (await api<{ items: Account[] }>('GET', '/v1/accounts')).items),
    }
  }
  else for (const r of [cache.expense, cache.income, cache.tag, cache.budget, cache.accounts]) if (r.error.value) void r.reload()
  return cache
}

export function resetCatalog(): void {
  cache = null
}

// 「上層／子類」；沒有上層就只有名稱
export function categoryLabel(list: Category[] | null, id: string): string {
  const c = list?.find((x) => x.id === id)
  if (!c) return '未分類'
  const parent = c.parent_id ? list?.find((x) => x.id === c.parent_id) : undefined
  return parent ? `${parent.name}／${c.name}` : c.name
}

// 設定頁異動分類或帳戶後呼叫，讓已載入的快取（草稿卡片的選項）保持最新
export function reloadCatalog(): void {
  if (!cache) return
  for (const r of [cache.expense, cache.income, cache.tag, cache.budget, cache.accounts]) void r.reload()
}
