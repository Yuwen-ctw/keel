import type { Router } from 'vue-router'

// 換頁是否為瀏覽紀錄移動（上一頁／下一頁／router.back() 等），供新版套用與總覽恢復捲動共用。
// 透過路由歷史的 listen 得知（info.type === 'pop'）。這個監聽要在路由自己開始監聽之前註冊（建立路由後立即安裝），
// 所以會在路由開始換頁前執行；另外監聽 window 的 popstate 則無法保證先於換頁守衛（實測守衛會先跑完）。
// 記下上一頁／下一頁的目標，只有換頁目標（或轉址前的目標）相符才視為上一頁，避免被取代的上一頁影響別次換頁；
// 每次換頁結束（成功、取消或失敗）都清除。
let popTarget: string | null = null
let byHistory = false

export function trackHistoryNavigation(router: Router): void {
  router.options.history.listen((to, _from, info) => {
    popTarget = info.type === 'pop' ? to : null
  })
  // 先於之後註冊的 beforeResolve 執行，所以它們讀到的是這次換頁的結果
  router.beforeResolve((to) => {
    byHistory = popTarget !== null && (to.fullPath === popTarget || to.redirectedFrom?.fullPath === popTarget)
  })
  router.afterEach(() => {
    popTarget = null
  })
}

// 進行中（beforeResolve 之後）或最近一次完成的換頁是否為瀏覽紀錄移動
export function isHistoryNavigation(): boolean {
  return byHistory
}
