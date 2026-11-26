import { createRouter, createWebHistory } from 'vue-router'
import { applyUpdate, hasPendingUpdate, takePopNavigation } from './lib/appUpdate'
import { authReady, currentUser } from './lib/auth'
import { installChunkRecovery } from './lib/chunkRecovery'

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
    { path: '/investments', component: () => import('./views/InvestmentsView.vue') },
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
// 上一頁／下一頁觸發的換頁不擋下（擋下會讓瀏覽紀錄錯亂）：照常在畫面內完成（舊版檔案仍在快取），
// 完成後再以 location.replace 原地換成新版，不新增瀏覽紀錄。
let replaceAfterNavigation = false
router.beforeResolve((to) => {
  const pop = takePopNavigation()
  if (!hasPendingUpdate()) return
  if (pop) {
    replaceAfterNavigation = true
    return
  }
  void applyUpdate(new URL(router.resolve(to).href, window.location.origin).href)
  return false
})
router.afterEach((to, _from, failure) => {
  if (!replaceAfterNavigation) return
  replaceAfterNavigation = false
  if (!failure) void applyUpdate(new URL(to.fullPath, window.location.origin).href, { replace: true })
})

// 頁面檔案載入失敗時：自動重載一次，仍失敗顯示修復畫面（見 lib/chunkRecovery）。
installChunkRecovery(router)

export default router
