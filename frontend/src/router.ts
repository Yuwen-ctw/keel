import { createRouter, createWebHistory } from 'vue-router'
import { applyUpdate, hasPendingUpdate, isBusy } from './lib/appUpdate'
import { authReady, currentUser } from './lib/auth'
import { installChunkRecovery } from './lib/chunkRecovery'
import { trackHistoryNavigation } from './lib/overviewNav'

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
// 是否為上一頁／下一頁，透過路由歷史的 listen 得知（info.type === 'pop'）。這個監聽在路由自己開始監聽之前註冊，
// 所以會在路由開始換頁前執行；另外監聽 window 的 popstate 則無法保證先於換頁守衛（實測守衛會先跑完）。
// 記下上一頁／下一頁的目標，只有換頁目標（或轉址前的目標）相符才視為上一頁，避免被取代的上一頁影響別次換頁；
// 每次換頁結束（成功、取消或失敗）都清除。
let popTarget: string | null = null
// 總覽恢復捲動位置也需要知道是否為瀏覽紀錄移動（見 lib/overviewNav）
trackHistoryNavigation(router)
router.options.history.listen((to, _from, info) => {
  popTarget = info.type === 'pop' ? to : null
})
router.afterEach(() => {
  popTarget = null
})
router.beforeResolve((to) => {
  const pop = popTarget !== null && (to.fullPath === popTarget || to.redirectedFrom?.fullPath === popTarget)
  // 有對話在回覆或附件上傳中：照常在畫面內換頁，整頁載入會中斷它們
  if (!hasPendingUpdate() || pop || isBusy()) return
  void applyUpdate(new URL(router.resolve(to).href, window.location.origin).href)
  return false
})

// 頁面檔案載入失敗時：自動重載一次，仍失敗顯示修復畫面（見 lib/chunkRecovery）。
installChunkRecovery(router)

export default router
