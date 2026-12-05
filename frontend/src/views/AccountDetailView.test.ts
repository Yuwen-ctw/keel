import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
vi.mock('../lib/dates', async (orig) => ({
  ...(await orig<typeof import('../lib/dates')>()),
  todayTaipei: () => '2026-11-25',
}))

import AccountDetailView from './AccountDetailView.vue'
import { ApiError } from '../lib/api'
import { resetCatalog } from '../lib/catalog'
import { STALE_MESSAGE } from '../lib/manualCreate'
import { clearNotice, notice } from '../lib/notice'

const account = (over: Record<string, unknown> = {}) => ({
  id: 'a1', name: '國泰銀行', type: 'cash', currency: 'TWD', balance: '52000', as_of: '2026-11-22', ...over,
})
const snap = (over: Record<string, unknown> = {}) => ({
  id: 's2', event_id: 'e2', date: '2026-11-22', amount: '52000', delta: null, change: '-300', source: 'manual', note: '', expense: null, ...over,
})
const first = {
  account: account(),
  snapshots: [
    snap(),
    snap({ id: 's1', event_id: 'e1', date: '2026-11-20', amount: '52300', change: null, source: 'chat' }),
  ],
  next: null as string | null,
}

let ioCallback: ((e: { isIntersecting: boolean }[]) => void) | null = null

async function mountView(id = 'a1') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/accounts/:id', component: AccountDetailView },
      { path: '/overview', component: { template: '<i/>' } },
    ],
  })
  await router.push(`/accounts/${id}`)
  await router.isReady()
  const w = mount(AccountDetailView, { global: { plugins: [router] }, attachTo: document.body })
  await flushPromises()
  return w
}

const dialog = () => document.body.querySelector('[role="dialog"]') as HTMLElement | null
async function clickText(text: string) {
  const b = [...document.body.querySelectorAll('button')].filter((x) => x.textContent?.trim() === text).at(-1)!
  b.click()
  await flushPromises()
}

beforeEach(() => {
  resetCatalog()
  apiMock.mockReset()
  ioCallback = null
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      constructor(cb: (e: { isIntersecting: boolean }[]) => void) {
        ioCallback = cb
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
  apiMock.mockImplementation(async (method: string, path: string) => {
    if (path.startsWith('/v1/accounts/a1/snapshots')) return first
    if (path === '/v1/accounts') return { items: [{ id: 'a1', name: '國泰銀行', type: 'cash', currency: 'TWD', status: 'active' }] }
    if (path.startsWith('/v1/categories')) return { items: [] }
    if (method === 'POST' && path === '/v1/events') return { id: 'am1' }
    return {}
  })
})
afterEach(() => {
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

describe('AccountDetailView', () => {
  it('頁首顯示帳戶名稱、目前餘額與日期', async () => {
    const w = await mountView()
    expect(w.get('[data-testid="ad-name"]').text()).toBe('國泰銀行')
    expect(w.get('[data-testid="ad-balance"]').text()).toBe('52,000')
    expect(w.get('[data-testid="ad-asof"]').text()).toContain('11/22')
  })

  it('列出日期、餘額、差額與來源，扣款快照的來源為支出摘要', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) =>
      path.startsWith('/v1/accounts/a1/snapshots')
        ? {
            ...first,
            snapshots: [
              snap({ source: 'chat', expense: { merchant: '全聯', item: '雜貨', occurred_on: '2026-11-20' } }),
              snap({ id: 's1', date: '2026-11-18', amount: '52300', change: '1200', source: 'upload' }),
            ],
          }
        : {})
    const w = await mountView()
    const rows = w.findAll('[data-testid="ad-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('11/22')
    expect(rows[0].text()).toContain('52,000')
    expect(rows[0].text()).toContain('−300')
    expect(rows[0].find('.chg').classes()).toContain('neg')
    expect(rows[0].text()).toContain('全聯 11/20')
    expect(rows[1].text()).toContain('+1,200')
    expect(rows[1].find('.chg').classes()).not.toContain('neg')
    expect(rows[1].text()).toContain('上傳')
  })

  it('扣款快照沒有店家時以品項為摘要', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) =>
      path.startsWith('/v1/accounts/a1/snapshots')
        ? { ...first, snapshots: [snap({ expense: { merchant: '', item: '午餐', occurred_on: '2026-11-21' } })] }
        : {})
    const w = await mountView()
    expect(w.get('[data-testid="ad-row"]').text()).toContain('午餐 11/21')
  })

  it('最舊一筆沒有差額', async () => {
    const w = await mountView()
    const rows = w.findAll('[data-testid="ad-row"]')
    expect(rows[1].find('.chg').text()).toBe('')
    expect(rows[1].text()).not.toMatch(/[+−]/)
  })

  it('載入中顯示骨架，不顯示 0', async () => {
    apiMock.mockImplementation(() => new Promise(() => {}))
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/accounts/:id', component: AccountDetailView }] })
    await router.push('/accounts/a1')
    await router.isReady()
    const w = mount(AccountDetailView, { global: { plugins: [router] } })
    await flushPromises()
    expect(w.text()).toContain('載入中…')
    expect(w.find('[data-testid="ad-balance"]').exists()).toBe(false)
    expect(w.text()).not.toMatch(/\b0\b/)
  })

  it('捲到底載入下一頁，帶 before 為上一頁最後一筆 id', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/accounts/a1/snapshots') && path.includes('before=s1'))
        return { ...first, snapshots: [snap({ id: 's0', date: '2026-11-01', amount: '50000', change: null })], next: null }
      if (path.startsWith('/v1/accounts/a1/snapshots')) return { ...first, next: 's1' }
      return {}
    })
    const w = await mountView()
    expect(w.findAll('[data-testid="ad-row"]')).toHaveLength(2)
    ioCallback!([{ isIntersecting: true }])
    await flushPromises()
    expect(apiMock).toHaveBeenLastCalledWith('GET', '/v1/accounts/a1/snapshots?limit=50&before=s1')
    expect(w.findAll('[data-testid="ad-row"]')).toHaveLength(3)
  })

  it('點一列開啟快照，修改金額送出 balance_snapshot 修改', async () => {
    const w = await mountView()
    await w.findAll('[data-testid="ad-row"]')[0].trigger('click')
    await flushPromises()
    expect(dialog()!.textContent).toContain('修改餘額')
    // 只有金額欄位，帳戶鎖定
    expect(dialog()!.querySelector('[name="delta"]')).toBeNull()
    const amount = dialog()!.querySelector('[name="amount"]') as HTMLInputElement
    expect(amount.value).toBe('52000')
    amount.value = '51000'
    amount.dispatchEvent(new Event('input'))
    await flushPromises()
    dialog()!.querySelector('form')!.dispatchEvent(new Event('submit'))
    await flushPromises()
    const post = apiMock.mock.calls.find((c) => c[0] === 'POST' && c[1] === '/v1/events')!
    expect(post[2].payload).toEqual({
      finance: { amendments: [{ target: 'balance_snapshot', target_id: 's2', action: 'update', set: { amount: '51000' } }] },
    })
    // 儲存後重新載入列表
    const loads = apiMock.mock.calls.filter((c) => String(c[1]).startsWith('/v1/accounts/a1/snapshots'))
    expect(loads.length).toBe(2)
    expect(dialog()).toBeNull()
  })

  it('作廢需確認，送出 void', async () => {
    const w = await mountView()
    await w.findAll('[data-testid="ad-row"]')[0].trigger('click')
    await flushPromises()
    await clickText('作廢')
    expect(document.body.textContent).toContain('確認作廢')
    await clickText('確認作廢')
    const post = apiMock.mock.calls.find((c) => c[0] === 'POST' && c[1] === '/v1/events')!
    expect(post[2].payload).toEqual({
      finance: { amendments: [{ target: 'balance_snapshot', target_id: 's2', action: 'void' }] },
    })
  })

  it('帳戶模式證券帳戶另列轉移區塊，投入為正、提出為負', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/accounts/a1/snapshots'))
        return { ...first, account: account({ type: 'brokerage', name: '台股證券' }) }
      if (path.startsWith('/v1/accounts/a1/transfers'))
        return {
          transfers: [
            { id: 't2', event_id: 'e5', date: '2026-11-21', amount: '-3000', counterparty_name: '國泰銀行', note: '' },
            { id: 't1', event_id: 'e4', date: '2026-11-10', amount: '5000', counterparty_name: '國泰銀行', note: '加碼' },
          ],
          next: null,
        }
      return {}
    })
    const w = await mountView()
    const rows = w.findAll('[data-testid="ad-transfer"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('−3,000')
    expect(rows[0].find('.chg').classes()).toContain('neg')
    expect(rows[1].text()).toContain('+5,000')
    expect(rows[1].text()).toContain('國泰銀行')
    expect(rows[1].text()).toContain('加碼')
    expect(apiMock).toHaveBeenCalledWith('GET', '/v1/accounts/a1/transfers?limit=50')
  })

  const brokerSnap = (id: string) => ({ ...first, account: account({ id, type: 'brokerage', name: id }) })
  const tr = (id: string, name: string) => ({ id, event_id: 'e' + id, date: '2026-11-21', amount: '100', counterparty_name: name, note: '' })

  it('換到別的帳戶時，A 較晚回來的轉移不會寫進 B', async () => {
    let releaseA!: (v: unknown) => void
    apiMock.mockImplementation((_m: string, path: string) => {
      if (path.startsWith('/v1/accounts/ba/snapshots')) return Promise.resolve(brokerSnap('ba'))
      if (path.startsWith('/v1/accounts/bb/snapshots')) return Promise.resolve(brokerSnap('bb'))
      if (path.startsWith('/v1/accounts/ba/transfers')) return new Promise((r) => (releaseA = r))
      if (path.startsWith('/v1/accounts/bb/transfers')) return Promise.resolve({ transfers: [tr('tb', '對手B')], next: null })
      return Promise.resolve({})
    })
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/accounts/:id', component: AccountDetailView }] })
    await router.push('/accounts/ba')
    await router.isReady()
    const w = mount(AccountDetailView, { global: { plugins: [router] }, attachTo: document.body })
    await flushPromises()
    await router.push('/accounts/bb')
    await flushPromises()
    releaseA({ transfers: [tr('ta', '對手A')], next: 'ta' })
    await flushPromises()
    const rows = w.findAll('[data-testid="ad-transfer"]').map((r) => r.text())
    expect(rows).toHaveLength(1)
    expect(rows[0]).toContain('對手B')
    expect(w.text()).not.toContain('對手A')
  })

  it('轉移載入中時捲到底不重複載入，載入完成後捲到底載入下一頁', async () => {
    let releaseFirst!: (v: unknown) => void
    apiMock.mockImplementation((_m: string, path: string) => {
      if (path.startsWith('/v1/accounts/a1/snapshots')) return Promise.resolve(brokerSnap('a1'))
      if (path.includes('/transfers') && path.includes('before=t1')) return Promise.resolve({ transfers: [tr('t0', '更早')], next: null })
      if (path.includes('/transfers')) return new Promise((r) => (releaseFirst = r))
      return Promise.resolve({})
    })
    const w = await mountView()
    const tEl = w.findAll('.sentinel')[1].element
    ioCallback!([{ isIntersecting: true, target: tEl } as never])
    await flushPromises()
    expect(apiMock.mock.calls.filter((c) => String(c[1]).includes('/transfers'))).toHaveLength(1)
    releaseFirst({ transfers: [tr('t1', '較新')], next: 't1' })
    await flushPromises()
    ioCallback!([{ isIntersecting: true, target: tEl } as never])
    await flushPromises()
    expect(apiMock).toHaveBeenLastCalledWith('GET', '/v1/accounts/a1/transfers?limit=50&before=t1')
    expect(w.findAll('[data-testid="ad-transfer"]')).toHaveLength(2)
  })

  it('快照的哨兵在轉移區塊之前，轉移的哨兵在其後', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) =>
      path.startsWith('/v1/accounts/a1/snapshots') ? brokerSnap('a1') : path.includes('/transfers') ? { transfers: [tr('t1', 'x')], next: null } : {})
    const w = await mountView()
    const html = w.html()
    const sentinels = [...html.matchAll(/class="sentinel"/g)].map((m) => m.index!)
    const transfers = html.indexOf('轉移</h2>')
    expect(sentinels).toHaveLength(2)
    expect(sentinels[0]).toBeLessThan(transfers)
    expect(sentinels[1]).toBeGreaterThan(transfers)
  })

  it('非證券帳戶不載入轉移', async () => {
    const w = await mountView()
    expect(w.find('[data-testid="ad-transfer"]').exists()).toBe(false)
    expect(apiMock.mock.calls.some((c) => String(c[1]).includes('/transfers'))).toBe(false)
  })

  it('API 回 404 時顯示找不到帳戶', async () => {
    apiMock.mockImplementation(async () => {
      throw new ApiError(404, 'not_found', '找不到')
    })
    const w = await mountView('zzz')
    expect(w.get('[data-testid="ad-notfound"]').text()).toContain('找不到帳戶')
  })

  describe('更新餘額', () => {
    const accountsReply = (status: string) => async (method: string, path: string) => {
      if (path.startsWith('/v1/accounts/a1/snapshots')) return first
      if (path === '/v1/accounts') return { items: [{ id: 'a1', name: '國泰銀行', type: 'cash', currency: 'TWD', status }] }
      if (method === 'POST' && path === '/v1/events/manual') return { created: true, event: {} }
      return { items: [] }
    }

    it('啟用中的帳戶頁首有加號，aria-label 更新餘額', async () => {
      apiMock.mockImplementation(accountsReply('active'))
      const w = await mountView()
      expect(w.find('button[aria-label="更新餘額"]').exists()).toBe(true)
    })

    it('已封存帳戶沒有加號', async () => {
      apiMock.mockImplementation(accountsReply('closed'))
      const w = await mountView()
      expect(w.find('button[aria-label="更新餘額"]').exists()).toBe(false)
    })

    it('帳戶資料載入中沒有加號', async () => {
      // 目錄已載入且帳戶為啟用中，但帳戶詳情仍在載入
      apiMock.mockImplementation((_m: string, path: string) => {
        if (path.startsWith('/v1/accounts/a1/snapshots')) return new Promise(() => {})
        return accountsReply('active')('GET', path)
      })
      const w = await mountView()
      expect(w.text()).toContain('載入中…')
      expect(w.find('button[aria-label="更新餘額"]').exists()).toBe(false)
    })

    it('目錄尚未載入完成時沒有加號', async () => {
      apiMock.mockImplementation(async (_m: string, path: string) => {
        if (path.startsWith('/v1/accounts/a1/snapshots')) return first
        return new Promise(() => {})
      })
      const w = await mountView()
      expect(w.find('button[aria-label="更新餘額"]').exists()).toBe(false)
    })

    it('更新成功：關閉面板、重新載入頁首與列表、顯示「已更新」', async () => {
      clearNotice()
      apiMock.mockImplementation(accountsReply('active'))
      const w = await mountView()
      await w.get('button[aria-label="更新餘額"]').trigger('click')
      await flushPromises()
      expect(dialog()!.textContent).toContain('更新餘額')
      const input = dialog()!.querySelector('input[name="delta"]') as HTMLInputElement
      input.value = '300'
      input.dispatchEvent(new Event('input'))
      await flushPromises()
      dialog()!.querySelector('form')!.dispatchEvent(new Event('submit'))
      await flushPromises()
      const loads = apiMock.mock.calls.filter((c) => String(c[1]).startsWith('/v1/accounts/a1/snapshots'))
      expect(loads.length).toBe(2)
      expect(dialog()).toBeNull()
      expect(notice.value).toBe('已更新')
    })

    async function openAndType(w: Awaited<ReturnType<typeof mountView>>, v: string) {
      await w.get('button[aria-label="更新餘額"]').trigger('click')
      await flushPromises()
      const input = dialog()!.querySelector('input[name="delta"]') as HTMLInputElement
      input.value = v
      input.dispatchEvent(new Event('input'))
      await flushPromises()
    }
    const submitDialog = async () => {
      dialog()!.querySelector('form')!.dispatchEvent(new Event('submit'))
      await flushPromises()
    }
    const snapshotLoads = () => apiMock.mock.calls.filter((c) => String(c[1]).startsWith('/v1/accounts/a1/snapshots')).length

    it('送出中關閉面板，請求完成後仍重新載入並顯示已更新', async () => {
      let release!: (v: unknown) => void
      apiMock.mockImplementation((m: string, path: string) =>
        m === 'POST' ? new Promise((r) => (release = r)) : accountsReply('active')(m, path))
      const w = await mountView()
      await openAndType(w, '300')
      await submitDialog()
      document.body.querySelector<HTMLElement>('[role="dialog"] button[aria-label="關閉"]')!.click()
      await flushPromises()
      expect(dialog()).toBeNull()
      expect(snapshotLoads()).toBe(1)
      release({ created: true, event: {} })
      await flushPromises()
      expect(snapshotLoads()).toBe(2)
      expect(notice.value).toBe('已更新')
    })

    it('stale 結果：提示為已儲存訊息、不被「已更新」覆蓋，面板關閉並重新載入', async () => {
      let posts = 0
      apiMock.mockImplementation(async (m: string, path: string) => {
        if (m === 'POST') {
          if (posts++ === 0) throw new ApiError(0, 'internal', '連線失敗')
          return { created: false, event: {} }
        }
        return accountsReply('active')(m, path)
      })
      const w = await mountView()
      await openAndType(w, '300')
      await submitDialog()
      expect(dialog()).not.toBeNull()
      const input = dialog()!.querySelector('input[name="delta"]') as HTMLInputElement
      input.value = '400'
      input.dispatchEvent(new Event('input'))
      await flushPromises()
      await submitDialog()
      expect(dialog()).toBeNull()
      expect(snapshotLoads()).toBe(2)
      expect(notice.value).toContain(STALE_MESSAGE)
    })

    const twoAccounts = (post: (m: string, p: string) => unknown) => async (m: string, path: string) => {
      if (m === 'POST') return post(m, path)
      if (path.startsWith('/v1/accounts/b1/snapshots')) return { ...first, account: account({ id: 'b1', name: '乙銀行' }) }
      if (path === '/v1/accounts')
        return { items: ['a1', 'b1'].map((id) => ({ id, name: id, type: 'cash', currency: 'TWD', status: 'active' })) }
      return accountsReply('active')(m, path)
    }

    it('A 帳戶送出中切到 B，A 完成時不關閉 B 的面板也不替 B 重新載入', async () => {
      let release!: (v: unknown) => void
      apiMock.mockImplementation(twoAccounts(() => new Promise((r) => (release = r))))
      const w = await mountView()
      await openAndType(w, '300')
      await submitDialog()
      await w.vm.$router.push('/accounts/b1')
      await flushPromises()
      await w.get('button[aria-label="更新餘額"]').trigger('click')
      await flushPromises()
      expect(dialog()).not.toBeNull()
      const before = apiMock.mock.calls.filter((c) => String(c[1]).startsWith('/v1/accounts/b1/snapshots')).length
      release({ created: true, event: {} })
      await flushPromises()
      expect(dialog()).not.toBeNull()
      expect(apiMock.mock.calls.filter((c) => String(c[1]).startsWith('/v1/accounts/b1/snapshots')).length).toBe(before)
      expect(notice.value).toBe('已更新')
    })

    it('A 送出中切到 B 再切回 A 並開啟面板：A 舊請求完成時不關閉新面板、保留輸入', async () => {
      let release!: (v: unknown) => void
      apiMock.mockImplementation(twoAccounts(() => new Promise((r) => (release = r))))
      const w = await mountView()
      await openAndType(w, '300')
      await submitDialog()
      await w.vm.$router.push('/accounts/b1')
      await flushPromises()
      await w.vm.$router.push('/accounts/a1')
      await flushPromises()
      await openAndType(w, '500')
      const before = snapshotLoads()
      release({ created: true, event: {} })
      await flushPromises()
      expect(dialog()).not.toBeNull()
      expect((dialog()!.querySelector('input[name="delta"]') as HTMLInputElement).value).toBe('500')
      expect(snapshotLoads()).toBe(before + 1)
      expect(notice.value).toBe('已更新')
    })

    it('A 結果不明後切到 B：面板輸入空白，送出的 ID 與 A 不同', async () => {
      apiMock.mockImplementation(
        twoAccounts(() => {
          throw new ApiError(0, 'internal', '連線失敗')
        }),
      )
      const w = await mountView()
      await openAndType(w, '300')
      await submitDialog()
      const idA = (apiMock.mock.calls.filter((c) => c[0] === 'POST').at(-1)![2] as { id: string }).id
      document.body.querySelector<HTMLElement>('[role="dialog"] button[aria-label="關閉"]')!.click()
      await flushPromises()
      await w.vm.$router.push('/accounts/b1')
      await flushPromises()
      await w.get('button[aria-label="更新餘額"]').trigger('click')
      await flushPromises()
      const input = dialog()!.querySelector('input[name="delta"]') as HTMLInputElement
      expect(input.value).toBe('')
      input.value = '300'
      input.dispatchEvent(new Event('input'))
      await flushPromises()
      await submitDialog()
      const idB = (apiMock.mock.calls.filter((c) => c[0] === 'POST').at(-1)![2] as { id: string }).id
      expect(idB).not.toBe(idA)
    })
  })

  describe('返回鍵', () => {
    afterEach(() => window.history.replaceState(null, ''))

    it('上一頁是總覽：返回鍵執行 router.back', async () => {
      const w = await mountView()
      window.history.replaceState({ back: '/overview?tab=nw' }, '')
      const back = vi.spyOn(w.vm.$router, 'back').mockImplementation(() => undefined)
      const push = vi.spyOn(w.vm.$router, 'push')
      await w.get('button[aria-label="回總覽"]').trigger('click')
      expect(back).toHaveBeenCalledTimes(1)
      expect(push).not.toHaveBeenCalled()
    })

    it('直接開網址：返回鍵導向 /overview?tab=nw', async () => {
      const w = await mountView()
      window.history.replaceState(null, '')
      const back = vi.spyOn(w.vm.$router, 'back')
      const push = vi.spyOn(w.vm.$router, 'push').mockResolvedValue(undefined)
      await w.get('button[aria-label="回總覽"]').trigger('click')
      expect(back).not.toHaveBeenCalled()
      expect(push).toHaveBeenCalledWith('/overview?tab=nw')
    })

    it('開過面板後返回仍回到總覽', async () => {
      const w = await mountView()
      window.history.replaceState({ back: '/overview?tab=nw' }, '')
      await w.findAll('[data-testid="ad-row"]')[0].trigger('click')
      await flushPromises()
      expect(dialog()).not.toBeNull()
      document.body.querySelector<HTMLElement>('[role="dialog"] button[aria-label="關閉"]')!.click()
      await flushPromises()
      expect(dialog()).toBeNull()
      const back = vi.spyOn(w.vm.$router, 'back').mockImplementation(() => undefined)
      const push = vi.spyOn(w.vm.$router, 'push')
      await w.get('button[aria-label="回總覽"]').trigger('click')
      expect(back).toHaveBeenCalledTimes(1)
      expect(push).not.toHaveBeenCalled()
    })
  })
})
