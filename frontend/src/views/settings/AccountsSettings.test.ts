import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

const reloadSpy = vi.fn()
vi.mock('../../lib/catalog', async (orig) => ({
  ...(await orig<typeof import('../../lib/catalog')>()),
  reloadCatalog: () => reloadSpy(),
}))

type SortableOpts = {
  handle: string
  group?: unknown
  disabled?: boolean
  onStart: () => void
  onEnd: (e: { item: Element; from: Element; to: Element; oldIndex: number; newIndex: number }) => void
}
const sortables = vi.hoisted(() => [] as { el: HTMLElement; opts: Record<string, unknown>; option: ReturnType<typeof vi.fn>; destroyed: boolean }[])
vi.mock('sortablejs', () => ({
  default: {
    create: (el: HTMLElement, opts: Record<string, unknown>) => {
      const s = { el, opts: { ...opts }, option: vi.fn((k: string, v: unknown) => (s.opts[k] = v)), destroyed: false }
      sortables.push(s)
      return { option: s.option, destroy: () => (s.destroyed = true) }
    },
  },
}))

import AccountsSettings from './AccountsSettings.vue'
import { ApiError } from '../../lib/api'
import { resetCatalog } from '../../lib/catalog'
import { btn, field, fieldError, hasBtn, setVal } from './testHelpers'

const accounts = [
  { id: 'a1', name: '玉山活存', institution: '玉山', type: 'cash', currency: 'TWD', status: 'active' },
  { id: 'a3', name: '郵局活存', institution: '郵局', type: 'cash', currency: 'TWD', status: 'closed' },
  { id: 'a2', name: '舊信用卡', institution: '', type: 'credit_card', currency: 'TWD', status: 'closed' },
]

let w: VueWrapper
let served: typeof accounts
function setup() {
  served = [...accounts]
  apiMock.mockImplementation(async (m: string, path: string) => {
    if (m === 'GET' && path === '/v1/accounts') return { items: served }
    if (m === 'GET' && path.startsWith('/v1/categories')) return { items: [] }
    return {}
  })
  w = mount(AccountsSettings, { attachTo: document.body })
}
const writes = () => apiMock.mock.calls.filter((c) => c[0] !== 'GET')

describe('AccountsSettings', () => {
  beforeEach(() => {
    apiMock.mockReset()
    reloadSpy.mockReset()
    resetCatalog()
    sortables.length = 0
  })
  afterEach(() => {
    w.unmount()
    document.body.innerHTML = ''
  })

  it('列表顯示名稱、類型、幣別與狀態文字', async () => {
    setup()
    await flushPromises()
    const rows = w.findAll('[data-testid="account-row"]')
    expect(rows).toHaveLength(3)
    expect(rows[0].text()).toContain('玉山活存')
    expect(rows[0].find('.st-sub').text()).toBe('TWD')
    expect(rows[0].text()).toContain('TWD')
    expect(rows[0].text()).toContain('使用中')
    expect(rows[1].text()).toContain('已關閉')
    expect(rows[2].find('.st-sub').text()).toBe('TWD')
  })

  it('新增證券帳戶未選籃子邊界 → 前端提示且不送出', async () => {
    setup()
    await flushPromises()
    await w.find('[data-testid="add-account"]').trigger('click')
    await setVal(field('名稱'), '富邦證券')
    await setVal(field('類型'), 'brokerage')
    btn('建立').click()
    await flushPromises()
    expect(fieldError('籃子邊界')).toContain('請選擇籃子邊界')
    expect(writes()).toHaveLength(0)
  })

  it('選了籃子邊界後送出正確內容', async () => {
    setup()
    await flushPromises()
    await w.find('[data-testid="add-account"]').trigger('click')
    await setVal(field('名稱'), '富邦證券')
    await setVal(field('類型'), 'brokerage')
    await setVal(field('籃子邊界'), 'account')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0]).toEqual([
      'POST',
      '/v1/accounts',
      { name: '富邦證券', institution: '', type: 'brokerage', currency: 'TWD', basket_mode: 'account' },
    ])
  })

  it('非證券帳戶建立不帶 basket_mode', async () => {
    setup()
    await flushPromises()
    await w.find('[data-testid="add-account"]').trigger('click')
    await setVal(field('名稱'), '錢包')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0][2]).toEqual({ name: '錢包', institution: '', type: 'cash', currency: 'TWD' })
  })

  it('後端欄位錯誤顯示在欄位下方', async () => {
    setup()
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path === '/v1/accounts') return { items: accounts }
      if (m === 'GET') return { items: [] }
      throw new ApiError(422, 'invalid', '名稱不得為空', 'name')
    })
    await flushPromises()
    await w.find('[data-testid="add-account"]').trigger('click')
    btn('建立').click()
    await flushPromises()
    expect(fieldError('名稱')).toBe('名稱不得為空')
  })

  it('改名與關閉帳戶走 PATCH', async () => {
    setup()
    await flushPromises()
    await w.findAll('[data-testid="account-row"]')[0].find('[data-testid="edit-account"]').trigger('click')
    await setVal(field('名稱'), '玉山薪轉')
    btn('儲存').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['PATCH', '/v1/accounts/a1', { name: '玉山薪轉' }])
    await w.findAll('[data-testid="account-row"]')[0].find('[data-testid="edit-account"]').trigger('click')
    expect(hasBtn('關閉帳戶')).toBe(true)
    btn('關閉帳戶').click()
    await flushPromises()
    expect(writes()[1]).toEqual(['PATCH', '/v1/accounts/a1', { status: 'closed' }])
  })
})

describe('AccountsSettings 分組拖曳排序', () => {
  beforeEach(() => {
    apiMock.mockReset()
    reloadSpy.mockReset()
    resetCatalog()
    sortables.length = 0
  })
  afterEach(() => {
    w.unmount()
    document.body.innerHTML = ''
  })

  const live = () => sortables.filter((s) => !s.destroyed)
  const names = () => w.findAll('[data-testid="account-row"]').map((r) => r.find('.name').text())
  const orderCalls = () => apiMock.mock.calls.filter((c) => c[0] === 'PUT' && c[1] === '/v1/accounts/order')
  // 模擬 SortableJS 已移動 DOM 後呼叫 onEnd；index 對應第幾個 Sortable（依畫面群組順序）
  async function drag(idx: number, oldIndex: number, newIndex: number) {
    const s = live()[idx]
    const item = s.el.children[oldIndex]
    s.el.removeChild(item)
    s.el.insertBefore(item, s.el.children[newIndex] ?? null)
    ;(s.opts as SortableOpts).onEnd({ item, from: s.el, to: s.el, oldIndex, newIndex })
    await flushPromises()
  }

  it('依類型分組顯示標題，沒有帳戶的類型不顯示，每列有拖曳把手', async () => {
    setup()
    await flushPromises()
    const titles = w.findAll('[data-testid="account-group-title"]').map((t) => t.text())
    expect(titles).toEqual(['現金存款', '信用卡'])
    expect(w.find('[aria-label="拖曳排序 玉山活存"]').exists()).toBe(true)
    expect(w.find('[aria-label="拖曳排序 舊信用卡"]').exists()).toBe(true)
  })

  it('每組一個 Sortable，使用 .drag-handle 且 group 不共用', async () => {
    setup()
    await flushPromises()
    expect(live()).toHaveLength(2)
    for (const s of live()) expect((s.opts as SortableOpts).handle).toBe('.drag-handle')
    const groups = live().map((s) => s.opts.group)
    expect(new Set(groups).size).toBe(2)
  })

  it('拖曳後送出該類型的新順序（含已關閉帳戶），成功後重新載入 catalog', async () => {
    setup()
    await flushPromises()
    await drag(0, 0, 1)
    expect(orderCalls()).toHaveLength(1)
    expect(orderCalls()[0][2]).toEqual({ type: 'cash', ids: ['a3', 'a1'] })
    expect(names()).toEqual(['郵局活存', '玉山活存', '舊信用卡'])
    expect(reloadSpy).toHaveBeenCalledTimes(1)
  })

  it('儲存中所有 Sortable 為 disabled，完成後恢復', async () => {
    setup()
    await flushPromises()
    let release: () => void = () => {}
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'PUT') await new Promise<void>((r) => (release = r))
      if (m === 'GET' && path === '/v1/accounts') return { items: served }
      return {}
    })
    const pending = drag(0, 0, 1)
    await flushPromises()
    for (const s of live()) expect(s.opts.disabled).toBe(true)
    release()
    await pending
    await flushPromises()
    for (const s of live()) expect(s.opts.disabled).toBe(false)
  })

  it('回 409 時顯示錯誤，列表回到伺服器順序', async () => {
    setup()
    await flushPromises()
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'PUT') throw new ApiError(409, 'conflict', '帳戶已在其他地方變更，請重新整理')
      if (m === 'GET' && path === '/v1/accounts') return { items: served }
      return {}
    })
    await drag(0, 0, 1)
    expect(w.find('.st-err').text()).toContain('帳戶已在其他地方變更')
    expect(names()).toEqual(['玉山活存', '郵局活存', '舊信用卡'])
    expect(reloadSpy).not.toHaveBeenCalled()
  })

  it('拖曳中資料更新時，放開後不存檔並重建 Sortable', async () => {
    setup()
    await flushPromises()
    const first = live()[0]
    ;(first.opts as SortableOpts).onStart()
    // 拖曳中新增帳戶，列表重新載入
    served = [{ id: 'a4', name: '新帳戶', institution: '', type: 'cash', currency: 'TWD', status: 'active' }, ...served]
    await w.find('[data-testid="add-account"]').trigger('click')
    await setVal(field('名稱'), '新帳戶')
    btn('建立').click()
    await flushPromises()
    const item = first.el.children[0]
    ;(first.opts as SortableOpts).onEnd({ item, from: first.el, to: first.el, oldIndex: 0, newIndex: 1 })
    await flushPromises()
    expect(names()).toEqual(['新帳戶', '玉山活存', '郵局活存', '舊信用卡'])
    expect(live()).toHaveLength(2)
    expect(orderCalls()).toHaveLength(0)
  })
})
