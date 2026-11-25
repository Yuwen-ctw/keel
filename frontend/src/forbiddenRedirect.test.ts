// 整合測試：真正的路由守衛＋api 預設的未授權處理（延遲載入 router），
// 驗證使用中收到 403 forbidden 會停在 /login 並顯示說明，而不是被守衛轉回 /chat。
import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h as hFn } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'

const h = vi.hoisted(() => ({ user: { value: null as unknown } }))
vi.mock('./lib/auth', async () => {
  const { ref } = await import('vue')
  h.user = ref<{ uid: string; email: string } | null>({ uid: 'u1', email: 'me@example.com' })
  return {
    currentUser: h.user,
    authReady: async () => {},
    getIdToken: async () => 'tok-1',
    // 模擬 Firebase：signOut 在 IndexedDB 清理（macrotask）後才清空使用者
    signOutAll: () =>
      new Promise<void>((r) =>
        setTimeout(() => {
          h.user.value = null
          r()
        }, 5),
      ),
    isEmulator: () => false,
    isGoogleRedirectHash: () => false,
    completeGoogleLogin: async () => false,
    emulatorLogin: async () => {},
    startGoogleLogin: () => {},
  }
})
vi.mock('./views/ChatView.vue', () => ({ default: { render: () => hFn('p', { class: 'chat' }, 'chat') } }))

import router from './router'
import App from './App.vue'
import { api, setTokenProvider } from './lib/api'

const AppShellStub = defineComponent({
  name: 'AppShell',
  setup: (_, { slots }) => () => hFn('div', { class: 'shell' }, slots.default?.()),
})

describe('使用中收到 403 forbidden', () => {
  it('登出後停在 /login 並顯示「此 Google 帳號沒有使用權限」，不被轉回 /chat', async () => {
    setTokenProvider(async () => 'tok-1')
    await router.push('/chat')
    const w = mount(App, { global: { plugins: [router], stubs: { AppShell: AppShellStub } } })
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/chat')

    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        new Response(JSON.stringify({ error: { code: 'forbidden', message: '此 Google 帳號沒有使用權限' } }), {
          status: 403,
          headers: { 'Content-Type': 'application/json' },
        }),
      ),
    )
    await api('GET', '/v1/drafts/summary').catch(() => undefined)
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/login'))
    await flushPromises()
    await new Promise((r) => setTimeout(r, 20))
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/login')
    expect(w.text()).toContain('此 Google 帳號沒有使用權限')
    vi.unstubAllGlobals()
    setTokenProvider(null)
  })
})
