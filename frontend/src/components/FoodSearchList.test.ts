import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'

const searchMock = vi.fn()
vi.mock('../lib/diet', async (orig) => ({
  ...(await orig<typeof import('../lib/diet')>()),
  searchFoods: (...a: unknown[]) => searchMock(...a),
}))

import FoodSearchList from './FoodSearchList.vue'
import type { Food } from '../lib/diet'

const nut = (energy: string) => ({
  energy, protein: '1', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
})
const food = (id: string, over: Partial<Food> = {}): Food => ({
  id, kind: 'food', owner: 'me', name: `豆漿${id}`, aliases: '', category: '', description: '', brand: '',
  base_amount: '100', base_unit: 'ml', nutrients: nut('35'), source: 'user', looked_up_at: null,
  status: 'active', units: [], ingredients: [], ...over,
})

const settle = async () => {
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
}

describe('FoodSearchList', () => {
  beforeEach(() => {
    searchMock.mockReset()
    vi.useFakeTimers()
  })
  afterEach(() => vi.useRealTimers())

  it('每列名稱、品牌、來源與每基準量熱量；範圍為自己的食品與衛福部', async () => {
    searchMock.mockResolvedValue({ foods: [food('1', { name: '無糖豆漿', brand: '統一' }), food('2', { owner: 'tfda', name: '豆漿' })], hasMore: false })
    const w = mount(FoodSearchList, { props: { query: '豆漿', active: true } })
    await settle()
    expect(searchMock).toHaveBeenCalledWith('豆漿', expect.objectContaining({ limit: 8, scope: 'all' }))
    const rows = w.findAll('[role="option"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('無糖豆漿')
    expect(rows[0].text()).toContain('統一')
    expect(rows[0].text()).toContain('我的食品')
    expect(rows[0].text()).toContain('每 100 ml 35 kcal')
    expect(rows[1].text()).toContain('衛福部')
  })

  it('loading／empty／error with retry', async () => {
    let resolve!: (v: unknown) => void
    searchMock.mockReturnValueOnce(new Promise((r) => (resolve = r)))
    const w = mount(FoodSearchList, { props: { query: '豆漿', active: true } })
    // 關鍵字的監看在畫面繪製前的同一輪執行
    await nextTick()
    expect(w.text()).toContain('搜尋中…')
    await vi.advanceTimersByTimeAsync(300)
    expect(w.text()).toContain('搜尋中…')
    resolve({ foods: [], hasMore: false })
    await flushPromises()
    expect(w.text()).toContain('無符合的食品')

    searchMock.mockRejectedValueOnce(new Error('連線失敗'))
    await w.setProps({ query: '豆' })
    await settle()
    expect(w.text()).toContain('連線失敗')
    searchMock.mockResolvedValueOnce({ foods: [food('1')], hasMore: false })
    await w.findAll('button').find((b) => b.text() === '重試')!.trigger('click')
    await flushPromises()
    expect(w.findAll('[role="option"]')).toHaveLength(1)
    expect(w.text()).not.toContain('連線失敗')
  })

  it('arrow keys and pickCurrent', async () => {
    searchMock.mockResolvedValue({ foods: [food('1'), food('2')], hasMore: false })
    const w = mount(FoodSearchList, { props: { query: '豆漿', active: true, extra: [{ ref: 'n', name: '自製豆漿' }] } })
    await settle()
    const opts = () => w.findAll('[role="option"]')
    expect(opts()).toHaveLength(3)
    expect(opts()[0].attributes('aria-selected')).toBe('true')
    w.vm.move(1)
    await flushPromises()
    expect(opts()[1].attributes('aria-selected')).toBe('true')
    w.vm.move(1)
    w.vm.move(1)
    await flushPromises()
    // 到底後回到第一項
    expect(opts()[0].attributes('aria-selected')).toBe('true')
    w.vm.move(-1)
    await flushPromises()
    expect(opts()[2].attributes('aria-selected')).toBe('true')
    expect(w.vm.pickCurrent()).toBe(true)
    const picked = w.emitted('pick')![0][0] as { id: string; owner: string; food?: Food }
    expect(picked).toMatchObject({ id: '2', ref: null, name: '豆漿2', owner: 'me' })
    expect(picked.food?.id).toBe('2')
  })

  it('沒有可選的項目時 pickCurrent 回 false', async () => {
    searchMock.mockResolvedValue({ foods: [], hasMore: false })
    const w = mount(FoodSearchList, { props: { query: '豆漿', active: true } })
    await settle()
    expect(w.vm.pickCurrent()).toBe(false)
    expect(w.emitted('pick')).toBeUndefined()
  })

  it('本草稿的新食品以名稱篩選、列在最上方，點選以 ref 引用', async () => {
    searchMock.mockResolvedValue({ foods: [food('1')], hasMore: false })
    const w = mount(FoodSearchList, {
      props: { query: '豆漿', active: true, extra: [{ ref: 'a', name: '自製豆漿' }, { ref: 'b', name: '蛋餅' }] },
    })
    await settle()
    const opts = w.findAll('[role="option"]')
    expect(opts).toHaveLength(2)
    expect(opts[0].text()).toContain('自製豆漿（新食品）')
    await opts[0].trigger('click')
    expect(w.emitted('pick')![0][0]).toEqual({ id: null, ref: 'a', name: '自製豆漿', owner: 'new' })
  })

  it('不在作用中時不搜尋、不顯示', async () => {
    searchMock.mockResolvedValue({ foods: [food('1')], hasMore: false })
    const w = mount(FoodSearchList, { props: { query: '豆漿', active: false } })
    await settle()
    expect(searchMock).not.toHaveBeenCalled()
    expect(w.find('[role="listbox"]').exists()).toBe(false)
  })
})
