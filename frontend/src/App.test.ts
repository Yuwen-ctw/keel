import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import App from './App.vue'
import { recoveryState } from './lib/chunkRecovery'

const AppShellStub = defineComponent({
  name: 'AppShell',
  setup: (_, { slots }) => () => h('div', { class: 'shell' }, slots.default?.()),
})

function makeRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/login', component: { template: '<p class="login">login</p>' }, meta: { public: true } },
      { path: '/chat', component: { template: '<p class="chat">chat</p>' } },
    ],
  })
}

describe('App', () => {
  afterEach(() => {
    recoveryState.value = null
  })

  it('初始導覽完成前不掛 AppShell', async () => {
    const router = makeRouter()
    let release!: () => void
    router.beforeEach(() => new Promise<void>((r) => (release = r)))
    const w = mount(App, { global: { plugins: [router], stubs: { AppShell: AppShellStub } } })
    const nav = router.push('/chat')
    await flushPromises()
    expect(w.find('.shell').exists()).toBe(false)
    release()
    await nav
    await flushPromises()
    expect(w.find('.shell').exists()).toBe(true)
    expect(w.find('.chat').exists()).toBe(true)
  })

  it('公開路由（登入頁）不掛 AppShell', async () => {
    const router = makeRouter()
    await router.push('/login')
    const w = mount(App, { global: { plugins: [router], stubs: { AppShell: AppShellStub } } })
    await flushPromises()
    expect(w.find('.shell').exists()).toBe(false)
    expect(w.find('.login').exists()).toBe(true)
  })

  it('recoveryState 非 null 時只顯示修復畫面', async () => {
    const router = makeRouter()
    await router.push('/chat')
    const w = mount(App, { global: { plugins: [router], stubs: { AppShell: AppShellStub } } })
    await flushPromises()
    expect(w.find('.chat').exists()).toBe(true)
    recoveryState.value = { stage: 'repair', url: 'u', file: '', at: 't' }
    await flushPromises()
    expect(w.text()).toContain('網頁版本更新失敗')
    expect(w.find('.chat').exists()).toBe(false)
  })
})
