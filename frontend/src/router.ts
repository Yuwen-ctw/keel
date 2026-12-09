import { createRouter, createWebHistory } from 'vue-router'
import { applyUpdate, hasPendingUpdate, isBusy } from './lib/appUpdate'
import { authReady, currentUser } from './lib/auth'
import { bootDone, bootFail } from './lib/boot'
import { installChunkRecovery, isChunkLoadError, recoveryState } from './lib/chunkRecovery'
import { isHistoryNavigation, trackHistoryNavigation } from './lib/historyNav'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/overview' },
    { path: '/login', component: () => import('./views/LoginView.vue'), meta: { public: true } },
    { path: '/chat', component: () => import('./views/ChatView.vue') },
    // 對話 ID 只接受 UUID 格式；其他值由下一條路由導回 /chat
    {
      path: '/chat/:id([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})',
      component: () => import('./views/ChatView.vue'),
    },
    { path: '/chat/:rest(.*)', redirect: '/chat' },
    { path: '/review', component: () => import('./views/ReviewView.vue') },
    { path: '/overview', component: () => import('./views/OverviewView.vue') },
    { path: '/budgets/:id', component: () => import('./views/BudgetDetailView.vue') },
    { path: '/accounts/:id', component: () => import('./views/AccountDetailView.vue') },
    { path: '/investments', redirect: '/overview?tab=inv' },
    { path: '/investments/:instrumentId', component: () => import('./views/InvestmentTradesView.vue') },
    { path: '/records', component: () => import('./views/RecordsView.vue') },
    { path: '/reports', component: () => import('./views/ReportsView.vue') },
    {
      path: '/settings',
      component: () => import('./views/SettingsView.vue'),
      children: [
        { path: 'accounts', component: () => import('./views/settings/AccountsSettings.vue') },
        { path: 'categories', component: () => import('./views/settings/CategoriesSettings.vue') },
        { path: 'budget-rules', component: () => import('./views/settings/BudgetRulesSettings.vue') },
        { path: 'prices', component: () => import('./views/settings/PricesSettings.vue') },
        { path: 'recurring', component: () => import('./views/settings/RecurringSettings.vue') },
        { path: 'instructions', component: () => import('./views/settings/InstructionsSettings.vue') },
        { path: 'nutrient-targets', component: () => import('./views/settings/NutrientTargetsSettings.vue') },
        { path: 'foods', component: () => import('./views/settings/FoodsSettings.vue') },
        { path: 'foods/new', component: () => import('./views/settings/FoodEditor.vue') },
        { path: 'foods/tfda/:id', component: () => import('./views/settings/TFDAFoodView.vue'), props: true },
        { path: 'foods/:id', component: () => import('./views/settings/FoodEditor.vue'), props: true },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/overview' },
  ],
})

router.beforeEach(async (to) => {
  try {
    await authReady()
  } catch {
    // 初始化失敗視為未登入，由登入頁顯示錯誤
  }
  if (!to.meta.public && !currentUser.value) return '/login'
  if (to.path === '/login' && currentUser.value) return '/overview'
})

// 有新版待套用時，換頁改為整頁載入最終目標（此時授權守衛已處理過導向），載入的就是新版。
// 上一頁／下一頁觸發的換頁不套用：擋下會弄亂瀏覽紀錄；而剛按上一頁時要求新 SW 接管，Chrome 實測會卡住數秒
// （接管逾時後載入的仍是舊版）。所以照常在畫面內完成（舊版檔案通常仍在快取；若已被別的分頁啟用新版而清除，
// 由載入失敗的處理接手），留到下次一般換頁或回到分頁時再套用。
// 是否為上一頁／下一頁由 lib/historyNav 判斷（總覽恢復捲動位置也用同一份結果）。
trackHistoryNavigation(router)
router.beforeResolve((to) => {
  // 有對話在回覆或附件上傳中：照常在畫面內換頁，整頁載入會中斷它們
  if (!hasPendingUpdate() || isHistoryNavigation() || isBusy()) return
  void applyUpdate(new URL(router.resolve(to).href, window.location.origin).href)
  return false
})

// 頁面檔案載入失敗時：自動重載一次，仍失敗顯示修復畫面（見 lib/chunkRecovery）。
installChunkRecovery(router)

// 啟動看門狗：第一次導覽成功（含導向登入頁）即完成；頁面檔案載入失敗已改顯示修復畫面時也交給它處理，
// 正在自動重載時不處理；其他導覽錯誤讓看門狗立即顯示（看門狗已完成後的錯誤會被忽略）。
// onError 要註冊在 installChunkRecovery 之後，才讀得到它設定的狀態。
router.afterEach((_to, _from, failure) => {
  if (!failure) bootDone()
})
router.onError((err) => {
  if (recoveryState.value) bootDone()
  else if (!isChunkLoadError(err)) bootFail(err instanceof Error ? err.message : String(err))
})

export default router
