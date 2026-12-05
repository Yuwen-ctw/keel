import { watch } from 'vue'
import type { LocationQuery, Router } from 'vue-router'

export type OverviewTab = 'budget' | 'nw' | 'inv'
export type BudgetPeriod = 'month' | 'year'

const TABS: readonly OverviewTab[] = ['budget', 'nw', 'inv']

function first(v: LocationQuery[string] | undefined): string | undefined {
  const s = Array.isArray(v) ? v[0] : v
  return typeof s === 'string' ? s : undefined
}

// 網址查詢參數轉成分頁與期間；不認得的值回預設（預算執行、本月）
export function parseOverviewQuery(q: LocationQuery): { tab: OverviewTab; period: BudgetPeriod } {
  const tab = first(q.tab)
  const period = first(q.period)
  return {
    tab: TABS.includes(tab as OverviewTab) ? (tab as OverviewTab) : 'budget',
    period: period === 'year' ? 'year' : 'month',
  }
}

// 預設值不帶參數
export function overviewQuery(tab: OverviewTab, period: BudgetPeriod): Record<string, string> {
  const q: Record<string, string> = {}
  if (tab !== 'budget') q.tab = tab
  if (period !== 'month') q.period = period
  return q
}

// 明細頁返回：上一頁是總覽時 back（回到原分頁、期間與捲動位置），否則導向對應的總覽分頁
export function goBackOr(router: Router, fallback: string): void {
  const prev: unknown = window.history.state?.back
  if (typeof prev === 'string' && prev.split('?')[0] === '/overview') router.back()
  else router.push(fallback)
}

// 離開總覽時的捲動位置，以總覽自己的瀏覽紀錄位置為鍵，取出一次後清除
const scrollByPosition = new Map<number, number>()

// 目前瀏覽紀錄的位置；總覽在 setup 時記下，離開時用（上一頁／下一頁離開時 history.state 已是目的地）
export function currentHistoryPosition(): number | undefined {
  const pos: unknown = window.history.state?.position
  return typeof pos === 'number' ? pos : undefined
}

export function saveOverviewScroll(pos: number | undefined, top: number): void {
  if (pos === undefined) return
  // 瀏覽紀錄在這個位置之後的項目已被截斷，舊的捲動量不再有效
  for (const k of [...scrollByPosition.keys()]) if (k > pos) scrollByPosition.delete(k)
  scrollByPosition.set(pos, top)
}

// 最近一次換頁是否為瀏覽紀錄移動（上一頁／下一頁／router.back()），由 trackHistoryNavigation 維護
let popTarget: string | null = null
let arrivedByHistory = false

// 記錄每次換頁是否為瀏覽紀錄移動：路由歷史的 listen 只在瀏覽紀錄移動時以 info.type === 'pop' 呼叫，
// 在換頁守衛之前執行；目標（或轉址前的目標）相符才算，換頁結束後清除。要在路由建立後立即安裝。
export function trackHistoryNavigation(router: Router): void {
  router.options.history.listen((to, _from, info) => {
    popTarget = info.type === 'pop' ? to : null
  })
  router.beforeResolve((to) => {
    arrivedByHistory = popTarget !== null && (to.fullPath === popTarget || to.redirectedFrom?.fullPath === popTarget)
  })
  router.afterEach(() => {
    popTarget = null
  })
}

// 進入總覽時呼叫一次：經由瀏覽紀錄移動進入才取出（並清除）這個位置的捲動量；
// 新 push 或 replace 進入時不恢復，並清掉這個位置以後的舊項目（新 push 已截斷前進的瀏覽紀錄）
export function takeOverviewScroll(): number | undefined {
  const byHistory = arrivedByHistory
  arrivedByHistory = false
  const pos = currentHistoryPosition()
  if (pos === undefined) return undefined
  if (!byHistory) {
    for (const k of [...scrollByPosition.keys()]) if (k >= pos) scrollByPosition.delete(k)
    return undefined
  }
  const top = scrollByPosition.get(pos)
  scrollByPosition.delete(pos)
  return top
}

// 主要資料第一次為非 null 時呼叫一次（快取命中時立即呼叫），給面板通知總覽「已顯示資料」
export function onFirstData(source: () => unknown, cb: () => void): void {
  let done = false
  watch(source, (v) => {
    if (done || v === null || v === undefined) return
    done = true
    cb()
  }, { immediate: true })
}
