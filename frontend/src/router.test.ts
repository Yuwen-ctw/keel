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

const u = vi.hoisted(() => ({ pending: false, busy: false, apply: vi.fn(async (_url: string, _opts?: { replace?: boolean }) => {}) }))
vi.mock('./lib/appUpdate', () => ({
  hasPendingUpdate: () => u.pending,
  isBusy: () => u.busy,
  applyUpdate: (...a: [string, { replace?: boolean }?]) => u.apply(...a),
}))

const b = vi.hoisted(() => ({ done: vi.fn(), fail: vi.fn() }))
vi.mock('./lib/boot', () => ({ bootDone: () => b.done(), bootFail: (m: string) => b.fail(m), markBoot: () => {} }))

// 修復畫面的狀態：頁面檔案載入失敗（訊息含 dynamically imported module）時設定；
// 訊息另含 reload 的表示第一次失敗、改為自動重載，不設定狀態
vi.mock('./lib/chunkRecovery', async () => {
  const { ref } = await import('vue')
  const recoveryState = ref<unknown>(null)
  const isChunkLoadError = (e: unknown) => String((e as Error).message).includes('dynamically imported module')
  return {
    recoveryState,
    isChunkLoadError,
    installChunkRecovery: (r: { onError: (fn: (e: unknown) => void) => void }) =>
      r.onError((e) => {
        if (isChunkLoadError(e) && !String((e as Error).message).includes('reload')) recoveryState.value = { stage: 'repair' }
      }),
  }
})

import router from './router'
import { recoveryState } from './lib/chunkRecovery'

describe('啟動看門狗', () => {
  beforeEach(async () => {
    h.user.value = null
    h.ready = () => Promise.resolve()
    await router.replace('/login').catch(() => {})
    b.done.mockClear()
    b.fail.mockClear()
    recoveryState.value = null
  })

  it('導覽成功時呼叫 bootDone', async () => {
    // 未登入導向登入頁也算完成
    await router.push('/login?boot=1')
    expect(b.done).toHaveBeenCalled()
  })

  it('頁面檔案載入失敗且已顯示修復畫面時呼叫 bootDone', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    router.addRoute({ path: '/boot-chunk-fail', component: () => Promise.reject(new Error('Failed to fetch dynamically imported module')) })
    await router.push('/boot-chunk-fail').catch(() => {})
    expect(recoveryState.value).not.toBeNull()
    expect(b.done).toHaveBeenCalledTimes(1)
    expect(b.fail).not.toHaveBeenCalled()
  })

  it('頁面檔案第一次載入失敗、正在自動重載時看門狗不顯示也不結束', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    router.addRoute({
      path: '/boot-chunk-reload',
      component: () => Promise.reject(new Error('Failed to fetch dynamically imported module (reload)')),
    })
    await router.push('/boot-chunk-reload').catch(() => {})
    expect(b.done).not.toHaveBeenCalled()
    expect(b.fail).not.toHaveBeenCalled()
  })

  it('非頁面檔案的導覽錯誤交給看門狗立即顯示', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    router.addRoute({ path: '/boot-other-fail', component: () => Promise.reject(new Error('boom')) })
    await router.push('/boot-other-fail').catch(() => {})
    expect(b.done).not.toHaveBeenCalled()
    expect(b.fail).toHaveBeenCalledWith('boom')
  })
})

describe('router 守衛', () => {
  beforeEach(async () => {
    h.user.value = null
    h.ready = () => Promise.resolve()
    u.pending = false
    u.busy = false
    u.apply.mockClear()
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

  it('/accounts/:id 對應帳戶明細頁', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    const r = router.resolve('/accounts/a1')
    expect(r.matched).toHaveLength(1)
    expect(r.params.id).toBe('a1')
    await router.push('/accounts/a1')
    expect(router.currentRoute.value.path).toBe('/accounts/a1')
  })

  it('/investments 導向投資組合分頁', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/investments')
    expect(router.currentRoute.value.path).toBe('/overview')
    expect(router.currentRoute.value.query.tab).toBe('inv')
  })

  it('authReady 失敗時視為未登入，仍可到登入頁', async () => {
    h.ready = () => Promise.reject(new Error('x'))
    await router.push('/chat')
    expect(router.currentRoute.value.path).toBe('/login')
  })

  it('有新版待套用時換頁以整頁載入前往目標', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/overview')
    u.pending = true
    await router.push('/settings/accounts')
    expect(router.currentRoute.value.path).toBe('/overview')
    expect(u.apply).toHaveBeenCalledWith(new URL('/settings/accounts', location.origin).href)
  })

  it('有新版但有對話在回覆或附件上傳中時，換頁照常不套用', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/overview')
    u.pending = true
    u.busy = true
    await router.push('/records')
    expect(router.currentRoute.value.path).toBe('/records')
    expect(u.apply).not.toHaveBeenCalled()
  })

  it('沒有新版時換頁照常', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/overview')
    await router.push('/records')
    expect(router.currentRoute.value.path).toBe('/records')
    expect(u.apply).not.toHaveBeenCalled()
  })

  it('套用新版時以最終解析的網址載入', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/overview')
    h.user.value = null
    u.pending = true
    await router.push('/settings')
    expect(u.apply).toHaveBeenCalledWith(new URL('/login', location.origin).href)
  })

  it('上一頁時照常在畫面內換頁，不套用新版', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/overview')
    await router.push('/records')
    u.pending = true
    const done = new Promise<void>((r) => {
      const off = router.afterEach(() => {
        off()
        r()
      })
    })
    router.back()
    await done
    await new Promise((r) => setTimeout(r, 0))
    expect(router.currentRoute.value.path).toBe('/overview')
    expect(u.apply).not.toHaveBeenCalled()
  })

  it('上一頁之後的一般換頁仍以整頁載入前往目標', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/overview')
    await router.push('/records')
    const done = new Promise<void>((r) => {
      const off = router.afterEach(() => {
        off()
        r()
      })
    })
    router.back()
    await done
    u.pending = true
    await router.push('/reports')
    expect(router.currentRoute.value.path).toBe('/overview')
    expect(u.apply).toHaveBeenCalledWith(new URL('/reports', location.origin).href)
  })

  it('上一頁的換頁被新的換頁取代時，新的換頁仍套用新版', async () => {
    h.user.value = { uid: 'u1', email: 'a@b.c' }
    await router.push('/overview')
    await router.push('/records')
    u.pending = true
    // 讓上一頁的換頁停在授權守衛，期間使用者又點了別的連結
    let release!: () => void
    h.ready = () => new Promise<void>((r) => (release = r))
    router.back()
    await new Promise((r) => setTimeout(r, 20))
    h.ready = () => Promise.resolve()
    const push = router.push('/reports')
    release()
    await push
    await new Promise((r) => setTimeout(r, 0))
    expect(u.apply).toHaveBeenCalledWith(new URL('/reports', location.origin).href)
  })
})
