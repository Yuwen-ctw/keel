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
