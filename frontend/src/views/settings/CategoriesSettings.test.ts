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

import CategoriesSettings from './CategoriesSettings.vue'
import { ApiError } from '../../lib/api'
import { resetCatalog } from '../../lib/catalog'
import { btn, field, fieldError, hasBtn, setVal } from './testHelpers'

type Cat = { id: string; kind: string; name: string; parent_id: string | null; status: string; merged_into: string | null; nature: string | null; currency?: string | null }
const cat = (id: string, name: string, parent: string | null = null, extra: Partial<Cat> = {}): Cat => ({
  id, kind: 'expense', name, parent_id: parent, status: 'active', merged_into: null, nature: null, ...extra,
})

let w: VueWrapper
let expense: Cat[]
function setup(mergeImpl?: () => unknown) {
  expense = [cat('p1', '伙食'), cat('c1', '外食', 'p1'), cat('p2', '餐飲'), cat('p3', '交通')]
  apiMock.mockImplementation(async (m: string, path: string, body?: { into?: string }) => {
    if (m === 'GET' && path.startsWith('/v1/categories?kind=expense')) return { items: expense }
    if (m === 'GET' && path.startsWith('/v1/categories?kind=budget'))
      return { items: [cat('b1', '生活', null, { kind: 'budget', currency: 'TWD' }), cat('b2', '美股', null, { kind: 'budget', currency: 'USD' }), cat('b3', '旅遊', null, { kind: 'budget', currency: 'TWD' })] }
    if (m === 'GET') return { items: [] }
    if (path.endsWith('/merge')) {
      if (mergeImpl) return mergeImpl()
      const c = expense.find((x) => path.includes(`/${x.id}/`))!
      c.merged_into = body!.into!
      return c
    }
    return {}
  })
  w = mount(CategoriesSettings, { attachTo: document.body })
}
const writes = () => apiMock.mock.calls.filter((c) => c[0] !== 'GET')
const rowOf = (name: string) => w.findAll('[data-testid="cat-row"]').find((r) => r.find('.name').text() === name)!

describe('CategoriesSettings', () => {
  beforeEach(() => {
    apiMock.mockReset()
    reloadSpy.mockReset()
    resetCatalog()
  })
  afterEach(() => {
    w.unmount()
    document.body.innerHTML = ''
  })

  it('兩層樹狀：子類在上層底下並縮排', async () => {
    setup()
    await flushPromises()
    const names = w.findAll('[data-testid="cat-row"]').map((r) => r.find('.name').text())
    expect(names).toEqual(['伙食', '外食', '餐飲', '交通'])
    expect(rowOf('伙食').classes()).not.toContain('child')
    expect(rowOf('外食').classes()).toContain('child')
  })

  it('合併後該分類顯示「已併入 伙食」', async () => {
    setup()
    await flushPromises()
    await rowOf('餐飲').find('[data-testid="manage"]').trigger('click')
    await setVal(field('合併到'), 'p1')
    btn('合併').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['POST', '/v1/categories/p2/merge', { into: 'p1' }])
    expect(rowOf('餐飲').text()).toContain('已併入 伙食')
  })

  it('後端回 invalid（循環合併）→ 錯誤顯示在表單欄位下方', async () => {
    setup(() => {
      throw new ApiError(422, 'invalid', '合併會形成循環', 'into')
    })
    await flushPromises()
    await rowOf('伙食').find('[data-testid="manage"]').trigger('click')
    await setVal(field('合併到'), 'p2')
    btn('合併').click()
    await flushPromises()
    expect(fieldError('合併到')).toBe('合併會形成循環')
    expect(rowOf('伙食').text()).not.toContain('已併入')
  })

  it('未選合併目標就送出：欄位下方顯示「請選擇合併目標」，不呼叫 API', async () => {
    setup()
    await flushPromises()
    await rowOf('餐飲').find('[data-testid="manage"]').trigger('click')
    btn('合併').click()
    await flushPromises()
    expect(fieldError('合併到')).toBe('請選擇合併目標')
    expect(writes()).toHaveLength(0)
  })

  it('已合併的分類可取消合併', async () => {
    setup()
    expense[2].merged_into = 'p1'
    await flushPromises()
    await rowOf('餐飲').find('[data-testid="manage"]').trigger('click')
    expect(hasBtn('合併')).toBe(false)
    btn('取消合併').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['POST', '/v1/categories/p2/unmerge'])
  })

  it('改名、設定資金性質、封存各送單一欄位的 PATCH', async () => {
    setup()
    await flushPromises()
    await rowOf('交通').find('[data-testid="manage"]').trigger('click')
    await setVal(field('名稱'), '通勤')
    btn('儲存名稱').click()
    await flushPromises()
    await setVal(field('資金性質'), 'business_cost')
    btn('儲存資金性質').click()
    await flushPromises()
    btn('封存').click()
    await flushPromises()
    expect(writes().map((c) => [c[1], c[2]])).toEqual([
      ['/v1/categories/p3', { name: '通勤' }],
      ['/v1/categories/p3', { nature: 'business_cost' }],
      ['/v1/categories/p3', { status: 'archived' }],
    ])
  })

  it('已封存的分類顯示「解除封存」取代「封存」，送出 PATCH status=active 後關閉面板', async () => {
    setup()
    expense[3].status = 'archived'
    await flushPromises()
    await rowOf('交通').find('[data-testid="manage"]').trigger('click')
    expect(hasBtn('封存')).toBe(false)
    btn('解除封存').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['PATCH', '/v1/categories/p3', { status: 'active' }])
    expect(hasBtn('解除封存')).toBe(false)
  })

  it('解除封存失敗（status 欄位錯誤）時顯示訊息', async () => {
    setup()
    expense[3].status = 'archived'
    await flushPromises()
    apiMock.mockImplementationOnce(async () => {
      throw new ApiError(400, 'invalid', '此分類未封存', 'status')
    })
    await rowOf('交通').find('[data-testid="manage"]').trigger('click')
    btn('解除封存').click()
    await flushPromises()
    expect(document.body.querySelector('[role="alert"]')?.textContent).toContain('此分類未封存')
  })

  it('解除封存進行中按鈕停用', async () => {
    setup()
    expense[3].status = 'archived'
    await flushPromises()
    let release!: () => void
    apiMock.mockImplementationOnce(() => new Promise<void>((r) => (release = r)))
    await rowOf('交通').find('[data-testid="manage"]').trigger('click')
    btn('解除封存').click()
    await flushPromises()
    expect(btn('解除封存').disabled).toBe(true)
    release()
    await flushPromises()
  })

  it('已封存且已合併的分類只顯示「取消合併」', async () => {
    setup()
    Object.assign(expense[2], { status: 'archived', merged_into: 'p1' })
    await flushPromises()
    await rowOf('餐飲').find('[data-testid="manage"]').trigger('click')
    expect(hasBtn('取消合併')).toBe(true)
    expect(hasBtn('解除封存')).toBe(false)
    expect(hasBtn('封存')).toBe(false)
  })

  it('使用中的分類沒有「解除封存」', async () => {
    setup()
    await flushPromises()
    await rowOf('交通').find('[data-testid="manage"]').trigger('click')
    expect(hasBtn('封存')).toBe(true)
    expect(hasBtn('解除封存')).toBe(false)
  })

  it('刪除：確認視窗取消不呼叫 API，確認後送 DELETE 並關閉面板', async () => {
    setup()
    await flushPromises()
    await rowOf('交通').find('[data-testid="manage"]').trigger('click')
    btn('刪除').click()
    await flushPromises()
    expect(document.body.textContent).toContain('確定要刪除「交通」？')
    btn('取消').click()
    await flushPromises()
    expect(writes()).toHaveLength(0)
    btn('刪除').click()
    await flushPromises()
    btn('確認刪除').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['DELETE', '/v1/categories/p3'])
    expect(reloadSpy).toHaveBeenCalled()
    expect(hasBtn('確認刪除')).toBe(false)
    expect(hasBtn('儲存名稱')).toBe(false)
  })

  it('刪除失敗時在面板顯示後端訊息', async () => {
    setup()
    await flushPromises()
    await rowOf('交通').find('[data-testid="manage"]').trigger('click')
    apiMock.mockImplementationOnce(async () => {
      throw new ApiError(409, 'conflict', '已有紀錄使用此分類，無法刪除')
    })
    btn('刪除').click()
    await flushPromises()
    btn('確認刪除').click()
    await flushPromises()
    expect(document.body.querySelector('[role="alert"]')?.textContent).toContain('已有紀錄使用此分類，無法刪除')
  })

  it('刪除進行中按鈕停用', async () => {
    setup()
    await flushPromises()
    await rowOf('交通').find('[data-testid="manage"]').trigger('click')
    let release!: () => void
    apiMock.mockImplementationOnce(() => new Promise<void>((r) => (release = r)))
    btn('刪除').click()
    await flushPromises()
    btn('確認刪除').click()
    await flushPromises()
    expect(btn('確認刪除').disabled).toBe(true)
    release()
    await flushPromises()
  })

  it('新增子分類帶 kind 與 parent_id', async () => {
    setup()
    await flushPromises()
    await w.find('[data-testid="add-category"]').trigger('click')
    await setVal(field('名稱'), '早餐')
    await setVal(field('上層分類'), 'p1')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['POST', '/v1/categories', { kind: 'expense', name: '早餐', parent_id: 'p1' }])
  })

  it('建立預算可選幣別，子預算不顯示幣別選擇', async () => {
    setup()
    await flushPromises()
    await w.findAll('.st-tab').find((b) => b.text() === '預算')!.trigger('click')
    await flushPromises()
    await w.find('[data-testid="add-category"]').trigger('click')
    await setVal(field('名稱'), '美股')
    await setVal(field('幣別'), 'USD')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['POST', '/v1/categories', { kind: 'budget', name: '美股', currency: 'USD' }])

    await w.find('[data-testid="add-category"]').trigger('click')
    await flushPromises()
    await setVal(field('上層分類'), 'b1')
    expect(() => field('幣別')).toThrow()
  })

  it('美元預算名稱旁顯示 USD 標記', async () => {
    setup()
    await flushPromises()
    await w.findAll('.st-tab').find((b) => b.text() === '預算')!.trigger('click')
    await flushPromises()
    expect(rowOf('生活').find('.cur-badge').exists()).toBe(false)
    expect(rowOf('美股').find('.cur-badge').text()).toBe('USD')
  })

  const mergeOptions = () => [...field<HTMLSelectElement>('合併到').options].map((o) => o.text)

  it('合併預算時只列同幣別的目標', async () => {
    setup()
    await flushPromises()
    await w.findAll('.st-tab').find((b) => b.text() === '預算')!.trigger('click')
    await flushPromises()
    await rowOf('生活').find('[data-testid="manage"]').trigger('click')
    expect(mergeOptions()).toEqual(['請選擇目標分類', '旅遊'])
    w.findComponent({ name: 'Sheet' }).vm.$emit('update:modelValue', false)
    await flushPromises()
    await rowOf('美股').find('[data-testid="manage"]').trigger('click')
    expect(mergeOptions()).toEqual(['請選擇目標分類'])
  })

  it('非預算分類的合併目標不受幣別影響', async () => {
    setup()
    await flushPromises()
    await rowOf('交通').find('[data-testid="manage"]').trigger('click')
    expect(mergeOptions()).toEqual(['請選擇目標分類', '伙食', '伙食／外食', '餐飲'])
  })
})

type SortableOpts = { handle: string; group: string; disabled?: boolean; onEnd: (e: { item: Element; from: Element; to: Element; oldIndex: number; newIndex: number }) => void }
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

describe('CategoriesSettings 拖拉排序', () => {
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
  const groupOf = (g: string) => live().find((s) => (s.opts as SortableOpts).group === g)!
  // 模擬 SortableJS 已移動 DOM 後呼叫 onEnd
  async function drag(g: string, oldIndex: number, newIndex: number) {
    const s = groupOf(g)
    const item = s.el.children[oldIndex]
    s.el.removeChild(item)
    s.el.insertBefore(item, s.el.children[newIndex] ?? null)
    ;(s.opts as SortableOpts).onEnd({ item, from: s.el, to: s.el, oldIndex, newIndex })
    await flushPromises()
  }
  const names = () => w.findAll('[data-testid="cat-row"]').map((r) => r.find('.name').text())
  const orderCalls = () => apiMock.mock.calls.filter((c) => c[0] === 'PUT' && c[1] === '/v1/categories/order')

  it('頂層清單與每個子清單各建立一個 Sortable，子清單的 group 名稱各不相同，都使用 .drag-handle', async () => {
    setup()
    await flushPromises()
    const groups = live().map((s) => (s.opts as SortableOpts).group)
    expect(groups).toContain('cat-top')
    expect(groups).toContain('cat-p1')
    expect(new Set(groups).size).toBe(groups.length)
    for (const s of live()) expect((s.opts as SortableOpts).handle).toBe('.drag-handle')
    expect(w.findAll('.drag-handle')).toHaveLength(4)
  })

  it('頂層拖拉後送出新順序，成功後呼叫 reloadCatalog', async () => {
    setup()
    await flushPromises()
    await drag('cat-top', 2, 0)
    expect(orderCalls()[0][2]).toEqual({ kind: 'expense', parent_id: null, ids: ['p3', 'p1', 'p2'] })
    expect(names()).toEqual(['交通', '伙食', '外食', '餐飲'])
    expect(reloadSpy).toHaveBeenCalled()
  })

  it('子清單拖拉只送該上層的子分類', async () => {
    setup()
    expense.push(cat('c2', '早餐', 'p1'))
    await flushPromises()
    await drag('cat-p1', 1, 0)
    expect(orderCalls()[0][2]).toEqual({ kind: 'expense', parent_id: 'p1', ids: ['c2', 'c1'] })
    expect(names()).toEqual(['伙食', '早餐', '外食', '餐飲', '交通'])
  })

  it('儲存中所有 Sortable 為 disabled，完成後恢復', async () => {
    setup()
    await flushPromises()
    let finish: (v: unknown) => void = () => {}
    const base = apiMock.getMockImplementation()!
    apiMock.mockImplementation((m: string, path: string, body?: unknown) =>
      m === 'PUT' ? new Promise((r) => (finish = r)) : base(m, path, body))
    await drag('cat-top', 0, 1)
    for (const s of live()) expect(s.opts.disabled).toBe(true)
    finish({})
    await flushPromises()
    for (const s of live()) expect(s.opts.disabled).toBe(false)
  })

  it('API 回 409 時顯示錯誤並重新載入列表，畫面回到伺服器順序', async () => {
    setup()
    await flushPromises()
    const base = apiMock.getMockImplementation()!
    apiMock.mockImplementation(async (m: string, path: string, body?: unknown) => {
      if (m === 'PUT') throw new ApiError(409, 'conflict', '分類已在其他地方變更，請重新整理')
      return base(m, path, body)
    })
    await drag('cat-top', 2, 0)
    expect(w.get('[role="alert"]').text()).toContain('分類已在其他地方變更')
    expect(names()).toEqual(['伙食', '外食', '餐飲', '交通'])
    expect(apiMock.mock.calls.filter((c) => c[0] === 'GET' && String(c[1]).startsWith('/v1/categories?kind=expense')).length).toBe(2)
  })

  it('已封存、已合併的分類也在清單中、可拖拉', async () => {
    setup()
    expense[2].status = 'archived'
    expense[3].merged_into = 'p1'
    await flushPromises()
    expect(names()).toEqual(['伙食', '外食', '餐飲', '交通'])
    await drag('cat-top', 0, 2)
    expect(orderCalls()[0][2]).toEqual({ kind: 'expense', parent_id: null, ids: ['p2', 'p3', 'p1'] })
  })

  it('切換種類、列表載入中時 Sortable 為 disabled，載入完成才恢復', async () => {
    setup()
    await flushPromises()
    let finish: (v: unknown) => void = () => {}
    const base = apiMock.getMockImplementation()!
    apiMock.mockImplementation((m: string, path: string, body?: unknown) =>
      m === 'GET' && path.includes('kind=budget') ? new Promise((r) => (finish = r)) : base(m, path, body))
    await w.findAll('.st-tab')[1].trigger('click')
    await flushPromises()
    expect(live().length).toBeGreaterThan(0)
    for (const s of live()) expect(s.opts.disabled).toBe(true)
    finish({ items: [] })
    await flushPromises()
    for (const s of live()) expect(s.opts.disabled).toBe(false)
  })

  it('切換種類時清除排序錯誤', async () => {
    setup()
    await flushPromises()
    const base = apiMock.getMockImplementation()!
    apiMock.mockImplementation(async (m: string, path: string, body?: unknown) => {
      if (m === 'PUT') throw new ApiError(409, 'conflict', '分類已在其他地方變更，請重新整理')
      return base(m, path, body)
    })
    await drag('cat-top', 2, 0)
    expect(w.find('[role="alert"]').exists()).toBe(true)
    await w.findAll('.st-tab')[1].trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').exists()).toBe(false)
  })

  it('拖拉中列表資料更新時，等放開後才重建 Sortable', async () => {
    setup()
    await flushPromises()
    const top = groupOf('cat-top')
    ;(top.opts as SortableOpts & { onStart: () => void }).onStart()
    expense.push(cat('p4', '購物', null))
    await w.findAll('.st-tab')[1].trigger('click')
    await w.findAll('.st-tab')[0].trigger('click')
    await flushPromises()
    expect(top.destroyed).toBe(false)
    ;(top.opts as SortableOpts).onEnd({ item: top.el.children[0], from: top.el, to: top.el, oldIndex: 0, newIndex: 0 })
    await flushPromises()
    expect(top.destroyed).toBe(true)
    expect(names()).toContain('購物')
  })

  it('拖拉中別處改了順序：放開後不存檔，畫面依伺服器的新順序', async () => {
    setup()
    await flushPromises()
    const top = groupOf('cat-top')
    ;(top.opts as SortableOpts & { onStart: () => void }).onStart()
    // 伺服器上順序變成 交通、餐飲、伙食
    const p1 = expense.splice(0, 2)
    expense.push(...p1)
    expense.splice(0, 2, expense[1], expense[0])
    await w.findAll('.st-tab')[1].trigger('click')
    await w.findAll('.st-tab')[0].trigger('click')
    await flushPromises()
    // 使用者拖的是開始時排第一的「伙食」，Vue 已依新資料把它移到第三，SortableJS 再把它放到最後
    const item = [...top.el.children].find((li) => li.textContent?.includes("伙食"))!
    top.el.removeChild(item)
    top.el.appendChild(item)
    ;(top.opts as SortableOpts).onEnd({ item, from: top.el, to: top.el, oldIndex: 0, newIndex: 2 })
    await flushPromises()
    expect(orderCalls()).toHaveLength(0)
    expect(names()).toEqual(['交通', '餐飲', '伙食', '外食'])
    await drag('cat-top', 0, 1)
    expect(orderCalls()[0][2]).toEqual({ kind: 'expense', parent_id: null, ids: ['p2', 'p3', 'p1'] })
  })

  it('放開事件沒有位置資訊時也會結束拖拉狀態，之後的拖拉照常存檔', async () => {
    setup()
    await flushPromises()
    const top = groupOf('cat-top')
    ;(top.opts as SortableOpts & { onStart: () => void }).onStart()
    expense.push(cat('p4', '購物', null))
    await w.findAll('.st-tab')[1].trigger('click')
    await w.findAll('.st-tab')[0].trigger('click')
    await flushPromises()
    ;(top.opts as unknown as { onEnd: (e: object) => void }).onEnd({ item: top.el.children[0], from: top.el, to: top.el })
    await flushPromises()
    await drag('cat-top', 3, 0)
    expect(orderCalls()[0][2]).toEqual({ kind: 'expense', parent_id: null, ids: ['p4', 'p1', 'p2', 'p3'] })
  })
})
