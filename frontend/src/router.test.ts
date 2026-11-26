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

  it('已登入時開 /login 轉到 /overview', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/review')
    await router.push('/login')
    expect(router.currentRoute.value.path).toBe('/overview')
  })

  it('首頁與未知路徑導向 /overview', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/')
    expect(router.currentRoute.value.path).toBe('/overview')
    await router.push('/review')
    await router.push('/no-such-page')
    expect(router.currentRoute.value.path).toBe('/overview')
  })

  it('對話路由只接受 UUID 格式的 ID，其他導回 /chat', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    const id = '0b8f2c3e-5d4a-4b6f-9e1a-2c3d4e5f6a7b'
    await router.push(`/chat/${id}`)
    expect(router.currentRoute.value.path).toBe(`/chat/${id}`)
    expect(router.currentRoute.value.params.id).toBe(id)
    await router.push('/chat/not-a-uuid')
    expect(router.currentRoute.value.path).toBe('/chat')
    await router.push('/chat/..%2Fevents')
    expect(router.currentRoute.value.path).toBe('/chat')
  })

  it('authReady 失敗時視為未登入，仍可到登入頁', async () => {
    h.ready = () => Promise.reject(new Error('x'))
    await router.push('/chat')
    expect(router.currentRoute.value.path).toBe('/login')
  })
})
