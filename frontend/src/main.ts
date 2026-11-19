import { createApp } from 'vue'
import './styles/tokens.css'
import './styles/base.css'
import App from './App.vue'
import router from './router'
import { setUnauthorizedHandler } from './lib/api'

setUnauthorizedHandler(() => {
  void router.replace('/login')
})

createApp(App).use(router).mount('#app')
