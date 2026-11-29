import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import FoodPicker from './FoodPicker.vue'
import type { Food } from '../lib/diet'

const food = (id: string, over: Partial<Food> = {}): Food =>
  ({ id, name: `蝦${id}`, brand: '', owner: 'me', ...over }) as Food

const mountPicker = (props: Record<string, unknown> = {}) =>
  mount(FoodPicker, { props: { pageSize: 2, label: '加一項', ...props }, attachTo: document.body })

async function search(w: ReturnType<typeof mountPicker>, q: string) {
  await w.find('input[type="search"]').setValue(q)
  vi.advanceTimersByTime(250)
  await flushPromises()
}

describe('FoodPicker', () => {
  let w: ReturnType<typeof mountPicker> | undefined
  beforeEach(() => {
    apiMock.mockReset()
    vi.useFakeTimers()
  })
  afterEach(() => {
    w?.unmount()
    w = undefined
    vi.useRealTimers()
  })

  it('選取 emit pick、exclude 的食品不顯示、衛福部有標籤', async () => {
    apiMock.mockResolvedValue({ foods: [food('1'), food('2', { owner: 'tfda' }), food('self')], has_more: false })
    w = mountPicker({ exclude: ['self'], pageSize: 8 })
    expect(document.activeElement).toBe(w.find('input[type="search"]').element)
    await search(w, '蝦')
    const picks = w.findAll('[data-testid="food-pick"]')
    expect(picks.map((p) => p.text())).toEqual(['蝦1', '蝦2衛福部'])
    expect(picks[1].find('[data-testid="tfda-tag"]').exists()).toBe(true)
    await picks[0].trigger('click')
    expect((w.emitted('pick')![0][0] as Food).id).toBe('1')
  })

  it('disabled 時取消也停用', async () => {
    apiMock.mockResolvedValue({ foods: [], has_more: false })
    w = mountPicker({ disabled: true })
    const cancel = w.findAll('button').find((b) => b.text() === '取消')!
    expect(cancel.attributes('disabled')).toBeDefined()
  })

  it('hasMore 時顯示載入更多，按下後追加；沒有更多時不顯示', async () => {
    apiMock.mockResolvedValueOnce({ foods: [food('1'), food('2')], has_more: true })
    w = mountPicker()
    await search(w, '蝦')
    const more = w.find('[data-testid="food-load-more"]')
    expect(more.text()).toBe('載入更多')
    apiMock.mockResolvedValueOnce({ foods: [food('3')], has_more: false })
    await more.trigger('click')
    await flushPromises()
    expect(apiMock.mock.calls[1][1]).toContain('offset=2')
    expect(w.findAll('[data-testid="food-pick"]')).toHaveLength(3)
    expect(w.find('[data-testid="food-load-more"]').exists()).toBe(false)
  })

  it('載入更多失敗顯示錯誤並保留清單', async () => {
    apiMock.mockResolvedValueOnce({ foods: [food('1'), food('2')], has_more: true })
    w = mountPicker()
    await search(w, '蝦')
    apiMock.mockRejectedValueOnce(new Error('連線中斷'))
    await w.find('[data-testid="food-load-more"]').trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').text()).toContain('連線失敗，請稍後再試')
    expect(w.findAll('[data-testid="food-pick"]')).toHaveLength(2)
  })

  it('disabled 時搜尋框與選取停用、不 emit', async () => {
    apiMock.mockResolvedValue({ foods: [food('1')], has_more: false })
    w = mountPicker()
    await search(w, '蝦')
    await w.setProps({ disabled: true })
    expect(w.find('input[type="search"]').attributes('disabled')).toBeDefined()
    const pick = w.find('[data-testid="food-pick"]')
    expect(pick.attributes('disabled')).toBeDefined()
    await pick.trigger('click')
    expect(w.emitted('pick')).toBeUndefined()
  })

  it('取消 emit cancel，actions slot 放在取消旁', async () => {
    w = mount(FoodPicker, {
      props: { pageSize: 8, label: '加一項' },
      slots: { actions: '<button type="button" class="extra">手動輸入</button>' },
    })
    expect(w.find('.extra').exists()).toBe(true)
    await w.findAll('button').find((b) => b.text() === '取消')!.trigger('click')
    expect(w.emitted('cancel')).toHaveLength(1)
  })

  it('第一頁失敗顯示錯誤並可重試；沒有符合時顯示無符合', async () => {
    apiMock.mockRejectedValueOnce(new Error('x'))
    w = mountPicker()
    await search(w, '蝦')
    expect(w.find('[role="alert"]').text()).toContain('連線失敗，請稍後再試')
    apiMock.mockResolvedValueOnce({ foods: [], has_more: false })
    await w.findAll('button').find((b) => b.text() === '重試')!.trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').exists()).toBe(false)
    expect(w.text()).toContain('無符合的食品')
  })

  it('全部被排除時也顯示無符合；輸入中不顯示', async () => {
    apiMock.mockResolvedValue({ foods: [food('self')], has_more: false })
    w = mountPicker({ exclude: ['self'] })
    await search(w, '蝦')
    expect(w.text()).toContain('無符合的食品')
    await w.find('input[type="search"]').setValue('蝦仁')
    expect(w.text()).not.toContain('無符合的食品')
  })

  it('scope=mine 時搜尋不帶 scope 參數；未指定時帶 scope=all', async () => {
    apiMock.mockResolvedValue({ foods: [food('1')], has_more: false })
    w = mountPicker({ scope: 'mine' })
    await search(w, '蝦')
    expect(apiMock.mock.calls[0][1]).not.toContain('scope=')
    w.unmount()
    apiMock.mockClear()
    w = mountPicker()
    await search(w, '蝦')
    expect(apiMock.mock.calls[0][1]).toContain('scope=all')
  })

  it('按 Esc 關閉（emit cancel）', async () => {
    w = mountPicker()
    await w.find('input[type="search"]').trigger('keydown', { key: 'Escape' })
    expect(w.emitted('cancel')).toHaveLength(1)
  })
})
