import { createRouter, createWebHistory } from 'vue-router'
import { currentUser } from './lib/auth'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/chat' },
    { path: '/login', component: () => import('./views/LoginView.vue'), meta: { public: true } },
    { path: '/chat', component: () => import('./views/ChatView.vue') },
    { path: '/chat/:id', component: () => import('./views/ChatView.vue') },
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
        { path: 'instruments', component: () => import('./views/settings/InstrumentsSettings.vue') },
        { path: 'prices', component: () => import('./views/settings/PricesSettings.vue') },
        { path: 'recurring', component: () => import('./views/settings/RecurringSettings.vue') },
        { path: 'instructions', component: () => import('./views/settings/InstructionsSettings.vue') },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/chat' },
  ],
})

router.beforeEach((to) => {
  if (!to.meta.public && !currentUser.value) return '/login'
  if (to.path === '/login' && currentUser.value) return '/chat'
})

export default router
