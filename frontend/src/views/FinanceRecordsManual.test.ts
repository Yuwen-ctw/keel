import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import FinanceRecords from './FinanceRecords.vue'
import { resetCatalog } from '../lib/catalog'
import { clearNotice, notice } from '../lib/notice'

const cat = (id: string, kind: string, name: string, extra: object = {}) => ({
  id, kind, name, parent_id: null, status: 'active', merged_into: null, ...extra,
})
const empty = { items: [], next: '', totals: { count: 0, by_currency: [] } }
let created = false
let postGate: Promise<unknown> | null = null
// 依序取用的 POST 結果覆寫：Error 代表丟出，物件代表回應
let postScript: Array<Error | Promise<unknown> | { created: boolean; event: unknown }> = []

// 伺服器回傳的財務明細一律帶齊所有陣列，沒有的是空陣列
const serverFinance = (f: object = {}) => ({
  expenses: [], incomes: [], budget_entries: [], transfers: [], balances: [], trades: [], ...f,
})

enableAutoUnmount(afterEach)

beforeEach(() => {
  apiMock.mockReset()
  resetCatalog()
  clearNotice()
  created = false
  postGate = null
  postScript = []
  apiMock.mockImplementation(async (method: string, path: string, body?: { payload?: unknown }) => {
    if (method === 'POST' && path === '/v1/events/manual') {
      if (postGate) await postGate
      const next = postScript.shift()
      if (next instanceof Error) throw next
      if (next) return await next
      created = true
      return { created: true, event: { id: 'x', payload: { finance: serverFinance((body?.payload as { finance?: object })?.finance) } } }
    }
    if (path.startsWith('/v1/expenses') || path.startsWith('/v1/incomes')) return empty
    if (path.startsWith('/v1/categories?kind=expense')) return { items: [cat('e1', 'expense', '餐飲')] }
    if (path.startsWith('/v1/categories?kind=income')) return { items: [cat('i1', 'income', '薪資')] }
    if (path.startsWith('/v1/categories?kind=tag')) return { items: [] }
    if (path.startsWith('/v1/categories?kind=budget')) return { items: [cat('b1', 'budget', '生活', { currency: 'TWD' })] }
    if (path.startsWith('/v1/accounts')) return { items: [] }
    if (path === '/v1/reports/accounts') return { accounts: [], excluded: {} }
    if (path === '/v1/instruments') return { items: [] }
    throw new Error('unexpected ' + path)
  })
})

async function mountView(url = '/records') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/records', component: FinanceRecords }] })
  await router.push(url)
  await router.isReady()
  const w = mount(FinanceRecords, { global: { plugins: [router] }, attachTo: document.body })
  await flushPromises()
  return w
}
const dlg = () => document.body.querySelector('[role="dialog"]') as HTMLElement | null
const listPaths = () =>
  apiMock.mock.calls.map((c) => c[1] as string).filter((p) => p.startsWith('/v1/expenses') || p.startsWith('/v1/incomes'))
const openAdd = async (w: ReturnType<typeof mount>) => {
  await w.find('button[aria-label="新增財務紀錄"]').trigger('click')
  await flushPromises()
}
const setAmount = async (v: string) => {
  const el = dlg()!.querySelector('input[name="amount"]') as HTMLInputElement
  el.value = v
  el.dispatchEvent(new Event('input'))
  await flushPromises()
}
const tab = (label: string) => [...dlg()!.querySelectorAll('.tab')].find((t) => t.textContent === label) as HTMLElement
const pickTab = async (label: string) => {
  tab(label).click()
  await flushPromises()
}
const save = async () => {
  dlg()!.querySelector('form')!.dispatchEvent(new Event('submit'))
  await flushPromises()
}

describe('FinanceRecords 手動新增', () => {
  it('在支出分頁按＋預設為支出', async () => {
    const w = await mountView()
    await openAdd(w)
    expect(dlg()!.getAttribute('aria-label')).toBe('新增財務紀錄')
    expect(tab('支出').getAttribute('aria-pressed')).toBe('true')
  })

  it('在收入分頁按＋預設為收入', async () => {
    const w = await mountView('/records?k=income')
    await openAdd(w)
    expect(tab('收入').getAttribute('aria-pressed')).toBe('true')
  })

  it('新增收入後切到收入分頁', async () => {
    const w = await mountView()
    await openAdd(w)
    await pickTab('收入')
    await setAmount('1000')
    await save()
    expect(created).toBe(true)
    expect(dlg()).toBeNull()
    expect(w.find('[data-testid="kind-income"]').attributes('aria-pressed')).toBe('true')
    expect(listPaths().at(-1)).toContain('/v1/incomes')
    expect(notice.value).toBe('已新增')
  })

  it('新增預算異動後停留原分頁並提示已新增', async () => {
    const w = await mountView()
    const before = listPaths().length
    await openAdd(w)
    await pickTab('預算')
    await setAmount('500')
    await save()
    expect(created).toBe(true)
    expect(dlg()).toBeNull()
    expect(w.find('[data-testid="kind-expense"]').attributes('aria-pressed')).toBe('true')
    expect(listPaths().length).toBe(before + 1)
    expect(notice.value).toBe('已新增')
  })

  it('儲存中關閉面板：請求完成後仍重新載入並提示已新增', async () => {
    let resolve!: () => void
    postGate = new Promise<void>((r) => (resolve = r))
    const w = await mountView()
    await openAdd(w)
    await setAmount('180')
    await save()
    ;(dlg()!.querySelector('button[aria-label="關閉"]') as HTMLElement).click()
    await flushPromises()
    expect(dlg()).toBeNull()
    const before = listPaths().length
    resolve()
    await flushPromises()
    expect(created).toBe(true)
    expect(listPaths().length).toBe(before + 1)
    expect(notice.value).toBe('已新增')
  })

  it('新增的紀錄落在目前列表期間之外仍提示已新增', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-11-22T04:00:00Z'))
    try {
      const w = await mountView('/records?p=last')
      const before = listPaths().length
      await openAdd(w)
      await setAmount('180')
      await save()
      expect(dlg()).toBeNull()
      expect(notice.value).toBe('已新增')
      expect(listPaths()).toHaveLength(before + 1)
      const q = new URLSearchParams(listPaths().at(-1)!.split('?')[1])
      expect([q.get('from'), q.get('to')]).toEqual(['2026-10-01', '2026-10-31'])
      expect(w.find('[data-testid="empty-state"]').exists()).toBe(true)
      expect(w.findAll('[data-testid="record"]')).toHaveLength(0)
    } finally {
      vi.useRealTimers()
    }
  })
  it('在收入分頁新增收入後停留收入分頁', async () => {
    const w = await mountView('/records?k=income')
    await openAdd(w)
    await setAmount('1000')
    await save()
    expect(created).toBe(true)
    expect(w.find('[data-testid="kind-income"]').attributes('aria-pressed')).toBe('true')
    expect(listPaths().at(-1)).toContain('/v1/incomes')
  })

  it('在收入分頁新增預算異動不切換分頁', async () => {
    const w = await mountView('/records?k=income')
    await openAdd(w)
    await pickTab('預算')
    await setAmount('500')
    await save()
    expect(created).toBe(true)
    expect(w.find('[data-testid="kind-income"]').attributes('aria-pressed')).toBe('true')
    expect(listPaths().at(-1)).toContain('/v1/incomes')
  })

  it('儲存中關閉再開啟：表單為空白，成功後列表重新載入且表單仍為空白', async () => {
    let resolve!: () => void
    postGate = new Promise<void>((r) => (resolve = r))
    const w = await mountView()
    await openAdd(w)
    await setAmount('180')
    await save()
    ;(dlg()!.querySelector('button[aria-label="關閉"]') as HTMLElement).click()
    await flushPromises()
    await openAdd(w)
    const amount = () => (dlg()!.querySelector('input[name="amount"]') as HTMLInputElement).value
    expect(amount()).toBe('')
    const before = listPaths().length
    resolve()
    await flushPromises()
    expect(created).toBe(true)
    expect(listPaths().length).toBe(before + 1)
    expect(notice.value).toBe('已新增')
    expect(amount()).toBe('')
  })

  it('不確定錯誤後重試儲存中關閉再開啟：表單空白，成功後列表重載且表單仍空白', async () => {
    let resolve!: (v: unknown) => void
    postScript = [new Error('net'), new Promise((r) => (resolve = r))]
    const w = await mountView()
    await openAdd(w)
    await setAmount('180')
    await save()
    expect(dlg()).not.toBeNull()
    await save()
    ;(dlg()!.querySelector('button[aria-label="關閉"]') as HTMLElement).click()
    await flushPromises()
    await openAdd(w)
    const amount = () => (dlg()!.querySelector('input[name="amount"]') as HTMLInputElement).value
    expect(amount()).toBe('')
    const before = listPaths().length
    resolve({ created: true, event: { id: 'x', payload: { finance: serverFinance({ expenses: [{ amount: '180' }] }) } } })
    await flushPromises()
    expect(listPaths().length).toBe(before + 1)
    expect(notice.value).toBe('已新增')
    expect(amount()).toBe('')
  })

  it('stale：依伺服器實際儲存的紀錄（支出）切分頁，而非送出的收入內容', async () => {
    postScript = [
      new Error('net'),
      { created: false, event: { id: 'x', payload: { finance: serverFinance({ expenses: [{ amount: '50' }] }) } } },
    ]
    const w = await mountView('/records?k=income')
    await openAdd(w)
    await setAmount('1000')
    await save()
    expect(dlg()).not.toBeNull()
    ;(dlg()!.querySelector('button[aria-label="關閉"]') as HTMLElement).click()
    await flushPromises()
    await openAdd(w)
    await setAmount('2000')
    await save()
    expect(dlg()).toBeNull()
    expect(w.find('[data-testid="kind-expense"]').attributes('aria-pressed')).toBe('true')
    expect(listPaths().at(-1)).toContain('/v1/expenses')
  })
})
