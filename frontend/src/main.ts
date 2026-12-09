import { createApp } from 'vue'
import './styles/tokens.css'
import './styles/base.css'
import App from './App.vue'
import router from './router'
import { registerSW } from 'virtual:pwa-register'
import { initAppUpdate, setBusySource } from './lib/appUpdate'
import { anyReplying } from './lib/chatReplies'
import { initComposerDrafts, uploadingAny } from './lib/composerDrafts'
import { setSignOutHandler, setTokenProvider, setUnauthorizedHandler } from './lib/api'
import { currentUser, getIdToken, initAuth, signOutAll } from './lib/auth'
import { applyFontSize } from './lib/fontSize'
import { initCatalogRefresh } from './lib/catalog'
import { markBoot } from './lib/boot'

// 主程式開始執行：啟動看門狗進入「取得登入設定」
markBoot('auth-config')

// 掛載前套用裝置的字體大小，避免閃動
applyFontSize()

setTokenProvider(getIdToken)
setSignOutHandler(signOutAll)
setUnauthorizedHandler((reason) => {
  void router.replace(reason ? { path: '/login', query: { reason } } : '/login')
})
// 不擋掛載；路由守衛會等 authReady
void initAuth().catch(() => {})

// 有對話在回覆或附件上傳中時，新版不接管（重新載入會中斷它們）
setBusySource(() => anyReplying.value || uploadingAny.value)
initComposerDrafts()
// App 回到前景時讓分類快取跟上其他裝置或分頁的異動
initCatalogRefresh(document, () => currentUser.value !== null)

// 只在正式建置註冊 service worker（開發伺服器沒有 sw.js）。
if (import.meta.env.PROD) initAppUpdate({ register: registerSW })

createApp(App).use(router).mount('#app')
