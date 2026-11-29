import { createApp } from 'vue'
import './styles/tokens.css'
import './styles/base.css'
import App from './App.vue'
import router from './router'
import { registerSW } from 'virtual:pwa-register'
import { initAppUpdate } from './lib/appUpdate'
import { setSignOutHandler, setTokenProvider, setUnauthorizedHandler } from './lib/api'
import { getIdToken, initAuth, signOutAll } from './lib/auth'
import { applyFontSize } from './lib/fontSize'

// 掛載前套用裝置的字體大小，避免閃動
applyFontSize()

setTokenProvider(getIdToken)
setSignOutHandler(signOutAll)
setUnauthorizedHandler((reason) => {
  void router.replace(reason ? { path: '/login', query: { reason } } : '/login')
})
// 不擋掛載；路由守衛會等 authReady
void initAuth().catch(() => {})

// 只在正式建置註冊 service worker（開發伺服器沒有 sw.js）。
if (import.meta.env.PROD) initAppUpdate({ register: registerSW })

createApp(App).use(router).mount('#app')
