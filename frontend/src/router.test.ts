import { beforeEach, describe, expect, it, vi } from 'vitest'

const h = vi.hoisted(() => ({ user: { value: null as unknown }, ready: null as unknown as () => Promise<void> }))
vi.mock('./lib/auth', async () => {
  const { ref } = await import('vue')
  h.user = ref<{ uid: string; email: string } | null>(null)
  return {
    currentUser: h.user,
    authReady: () => h.ready(),
  }
})

import router from './router'

describe('router 守衛', () => {
  beforeEach(async () => {
    h.user.value = null
    h.ready = () => Promise.resolve()
    await router.replace('/login').catch(() => {})
  })

  it('authReady 完成前不決定導向；完成後已登入者進 /chat 不經過 /login', async () => {
    let release!: () => void
    h.ready = () =>
      new Promise<void>((r) => {
        release = () => {
          h.user.value = { uid: 'u1', email: 'a@b.c' }
          r()
        }
      })
    const visited: string[] = []
    const off = router.beforeResolve((to) => {
      visited.push(to.path)
    })
    const nav = router.push('/chat')
    await new Promise((r) => setTimeout(r, 0))
    expect(router.currentRoute.value.path).not.toBe('/chat')
    release()
    await nav
    off()
    expect(router.currentRoute.value.path).toBe('/chat')
    expect(visited).not.toContain('/login')
  })

  it('未登入時導向 /login', async () => {
    await router.push('/settings')
    expect(router.currentRoute.value.path).toBe('/login')
  })

  it('已登入時開 /login 轉到 /chat', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/review')
    await router.push('/login')
    expect(router.currentRoute.value.path).toBe('/chat')
  })

  it('authReady 失敗時視為未登入，仍可到登入頁', async () => {
    h.ready = () => Promise.reject(new Error('x'))
    await router.push('/chat')
    expect(router.currentRoute.value.path).toBe('/login')
  })
})
