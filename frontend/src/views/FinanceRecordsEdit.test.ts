import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import FinanceRecords from './FinanceRecords.vue'
import { ApiError } from '../lib/api'
import { resetCatalog } from '../lib/catalog'
import { notice } from '../lib/notice'

const cats = [
  { id: 'food', kind: 'expense', name: '飲食', parent_id: null, status: 'active', merged_into: null },
  { id: 'lunch', kind: 'expense', name: '午餐', parent_id: 'food', status: 'active', merged_into: null },
  { id: 'tran', kind: 'expense', name: '交通', parent_id: null, status: 'active', merged_into: null },
]
const incomeCats = [{ id: 'salary', kind: 'income', name: '薪資', parent_id: null, status: 'active', merged_into: null }]
const tags = [
  { id: 't1', kind: 'tag', name: '出差', parent_id: null, status: 'active', merged_into: null },
  { id: 't2', kind: 'tag', name: '報帳', parent_id: null, status: 'active', merged_into: null },
]
const accts = [
  { id: 'a1', name: '國泰銀行', type: 'cash', currency: 'TWD', status: 'active' },
  { id: 'a2', name: '台新銀行', type: 'cash', currency: 'TWD', status: 'active' },
]
const row = (over: Record<string, unknown> = {}) => ({
  line_id: 'l1', event_id: 'e1', date: '2026-11-22', amount: '120', currency: 'TWD', category_id: 'lunch', category_name: '午餐',
  parent_name: '飲食', item: '便當', merchant: '好吃店', note: '加辣', source_type: 'chat', tag_ids: ['t1', 't2'],
  budget_override_id: null, ...over,
})
const incomeRow = (over: Record<string, unknown> = {}) => ({
  line_id: 'i1', event_id: 'e9', date: '2026-11-05', amount: '72000', currency: 'TWD', category_id: 'salary', category_name: '薪資',
  parent_name: '', account_name: '國泰銀行', basket_account_name: '台股證券', account_id: 'a1', basket_account_id: 'b9',
  note: '十一月', source_type: 'import', ...over,
})
const page = (items: unknown[]) => ({ items, next: '', totals: { count: items.length, by_currency: [] } })

let confirm: () => unknown
let incomes: unknown[]

async function mountView(url = '/records') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/records', component: FinanceRecords }] })
  await router.push(url)
  await router.isReady()
  const w = mount(FinanceRecords, { global: { plugins: [router] }, attachTo: document.body })
  await flushPromises()
  // 消費類型預設收合，先展開才點得到明細
  for (const b of w.findAll('[data-testid="type-group"] button[aria-expanded="false"]')) await b.trigger('click')
  await w.get('[data-testid="record"]').trigger('click')
  await flushPromises()
  return w
}

const dialogs = () => [...document.body.querySelectorAll('[role="dialog"]')] as HTMLElement[]
const dialog = () => dialogs()[0] ?? null
const field = (name: string) => dialog()!.querySelector(`[name="${name}"]`) as HTMLInputElement
async function setField(name: string, v: string) {
  const el = field(name)
  el.value = v
  el.dispatchEvent(new Event(el.tagName === 'SELECT' ? 'change' : 'input'))
  await flushPromises()
}
async function clickText(text: string) {
  const b = [...document.body.querySelectorAll('button')].filter((x) => x.textContent?.trim() === text).at(-1)!
  b.click()
  await flushPromises()
}
async function submit() {
  dialog()!.querySelector('form')!.dispatchEvent(new Event('submit'))
  await flushPromises()
}
const posts = () => apiMock.mock.calls.filter((c) => c[0] === 'POST' && c[1] === '/v1/events')
const callsTo = (path: string) => apiMock.mock.calls.filter((c) => c[1] === path)
const listCalls = () => apiMock.mock.calls.filter((c) => String(c[1]).startsWith('/v1/expenses')).length

beforeEach(() => {
  resetCatalog()
  apiMock.mockReset()
  confirm = () => ({})
  incomes = [incomeRow()]
  apiMock.mockImplementation(async (method: string, path: string) => {
    if (path.startsWith('/v1/categories?kind=income')) return { items: incomeCats }
    if (path.startsWith('/v1/categories?kind=tag')) return { items: tags }
    if (path.startsWith('/v1/categories?kind=budget')) return { items: [] }
    if (path.startsWith('/v1/categories')) return { items: cats }
    if (path === '/v1/accounts') return { items: accts }
    if (path.startsWith('/v1/expenses')) return page([row()])
    if (path.startsWith('/v1/incomes')) return page(incomes)
    if (method === 'POST' && path === '/v1/events') return { id: 'am1' }
    if (path === '/v1/events/am1/confirm') return confirm()
    return {}
  })
})
afterEach(() => {
  document.body.innerHTML = ''
})

describe('財務紀錄頁修改已入帳的紀錄', () => {
  it('點支出開「修改支出」，唯讀顯示日期與來源，欄位帶入原值', async () => {
    const w = await mountView()
    expect(dialog()!.textContent).toContain('修改支出')
    expect(dialog()!.textContent).toContain('2026-11-22')
    expect(dialog()!.textContent).toContain('對話')
    expect(field('merchant').value).toBe('好吃店')
    expect(field('note').value).toBe('加辣')
    expect((dialog()!.querySelector('input[type="checkbox"][value="t2"]') as HTMLInputElement).checked).toBe(true)
    w.unmount()
  })

  it('改金額後儲存：建立修改提案並確認，只送有變更的欄位，關閉並重新載入', async () => {
    const w = await mountView()
    const before = listCalls()
    await setField('amount', '150')
    await submit()
    expect(posts()).toHaveLength(1)
    expect(posts()[0][2]).toMatchObject({
      kind: 'amendment',
      payload: { finance: { amendments: [{ target: 'expense_line', target_id: 'l1', action: 'update', set: { amount: '150' } }] } },
    })
    expect(callsTo('/v1/events/am1/confirm')).toHaveLength(1)
    expect(dialog()).toBeNull()
    expect(listCalls()).toBe(before + 1)
    w.unmount()
  })

  it('金額 120.00、標籤順序不同視為沒有變更：不建立修改提案', async () => {
    const w = await mountView()
    const before = listCalls()
    await setField('amount', '120.00')
    const t1 = dialog()!.querySelector('input[type="checkbox"][value="t1"]') as HTMLInputElement
    t1.click()
    await flushPromises()
    t1.click()
    await flushPromises()
    await submit()
    expect(posts()).toHaveLength(0)
    expect(dialog()).toBeNull()
    expect(listCalls()).toBe(before)
    w.unmount()
  })

  it('確認失敗：錯誤顯示、保持開啟；重試只確認不再建立；成功後不捨棄', async () => {
    let fail = true
    confirm = () => {
      if (fail) throw new ApiError(422, 'invalid', '分類已封存', 'amendments[0].set.category_id')
      return {}
    }
    const w = await mountView()
    await setField('category_id', 'tran')
    await submit()
    expect(dialog()).not.toBeNull()
    expect(dialog()!.textContent).toContain('分類已封存')
    fail = false
    await submit()
    expect(posts()).toHaveLength(1)
    expect(callsTo('/v1/events/am1/confirm')).toHaveLength(2)
    expect(dialog()).toBeNull()
    expect(callsTo('/v1/events/am1/discard')).toHaveLength(0)
    w.unmount()
  })

  it('確認失敗後取消：捨棄保留的草稿', async () => {
    confirm = () => {
      throw new ApiError(422, 'invalid', '分類已封存', 'amendments[0].set.category_id')
    }
    const w = await mountView()
    await setField('category_id', 'tran')
    await submit()
    await clickText('取消')
    expect(dialog()).toBeNull()
    expect(callsTo('/v1/events/am1/discard')).toHaveLength(1)
    w.unmount()
  })

  it('收入：改入帳帳戶產生 set.account_id，配息來源唯讀顯示', async () => {
    const w = await mountView('/records?k=income')
    expect(dialog()!.textContent).toContain('修改收入')
    expect(dialog()!.textContent).toContain('配息來源')
    expect(dialog()!.textContent).toContain('台股證券')
    await setField('account_id', 'a2')
    await submit()
    expect(posts()[0][2].payload.finance.amendments[0]).toEqual({
      target: 'income_line', target_id: 'i1', action: 'update', set: { account_id: 'a2' },
    })
    w.unmount()
  })

  it('作廢：確認後送出 void，關閉並重新載入', async () => {
    const w = await mountView()
    const before = listCalls()
    await clickText('作廢')
    expect(document.body.textContent).toContain('確定要作廢這筆支出？')
    await clickText('確認作廢')
    expect(posts()[0][2].payload.finance.amendments[0]).toEqual({ target: 'expense_line', target_id: 'l1', action: 'void' })
    expect(dialogs()).toHaveLength(0)
    expect(listCalls()).toBe(before + 1)
    w.unmount()
  })

  it('儲存途中關閉：確認成功後仍重新載入列表', async () => {
    let resolveConfirm!: (v: unknown) => void
    confirm = () => new Promise((r) => (resolveConfirm = r))
    const w = await mountView()
    const before = listCalls()
    await setField('amount', '150')
    await submit()
    ;(dialog()!.querySelector('[aria-label="關閉"]') as HTMLElement).click()
    await flushPromises()
    expect(dialog()).toBeNull()
    resolveConfirm({})
    await flushPromises()
    expect(listCalls()).toBe(before + 1)
    expect(callsTo('/v1/events/am1/discard')).toHaveLength(0)
    w.unmount()
  })

  it('儲存途中離開頁面：確認成功後不再載入列表', async () => {
    let resolveConfirm!: (v: unknown) => void
    confirm = () => new Promise((r) => (resolveConfirm = r))
    const w = await mountView()
    await setField('amount', '150')
    await submit()
    const before = listCalls()
    w.unmount()
    resolveConfirm({})
    await flushPromises()
    expect(listCalls()).toBe(before)
  })

  it('確認回應遺失後改內容再存、上一次其實已生效：關閉表單並重新載入列表', async () => {
    let n = 0
    confirm = () => {
      n++
      throw new Error('network')
    }
    apiMock.mockImplementation(async (method: string, path: string) => {
      if (path.startsWith('/v1/categories?kind=tag')) return { items: tags }
      if (path.startsWith('/v1/categories?kind=budget')) return { items: [] }
      if (path.startsWith('/v1/categories')) return { items: cats }
      if (path === '/v1/accounts') return { items: accts }
      if (path.startsWith('/v1/expenses')) return page([row()])
      if (method === 'POST' && path === '/v1/events') return { id: 'am1' }
      if (path === '/v1/events/am1/confirm') return confirm()
      if (method === 'PUT' && path === '/v1/events/am1') throw new ApiError(409, 'conflict', '只有草稿可以修改或作廢')
      if (method === 'GET' && path === '/v1/events/am1') return { id: 'am1', status: 'confirmed' }
      return {}
    })
    const w = await mountView()
    await setField('amount', '150')
    await submit()
    expect(n).toBe(1)
    const before = listCalls()
    await setField('amount', '160')
    await submit()
    expect(dialog()).toBeNull()
    expect(listCalls()).toBe(before + 1)
    expect(notice.value).toContain('上一次的修改已生效')
    w.unmount()
  })
})
