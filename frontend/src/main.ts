import { createApp } from 'vue'
import './styles/tokens.css'
import './styles/base.css'
import App from './App.vue'
import router from './router'
import { setSignOutHandler, setTokenProvider, setUnauthorizedHandler } from './lib/api'
import { getIdToken, initAuth, signOutAll } from './lib/auth'

setTokenProvider(getIdToken)
setSignOutHandler(signOutAll)
setUnauthorizedHandler((reason) => {
  void router.replace(reason ? { path: '/login', query: { reason } } : '/login')
})
// 不擋掛載；路由守衛會等 authReady
void initAuth().catch(() => {})

createApp(App).use(router).mount('#app')
