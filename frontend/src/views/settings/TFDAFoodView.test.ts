import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn(), back: vi.fn() }) }))

import TFDAFoodView from './TFDAFoodView.vue'

const food = {
  id: 't1', kind: 'food', owner: 'tfda', name: '白米', aliases: ['米飯', '大米'], category: '穀物類', description: '稻米去殼後的產品',
  brand: '', base_amount: '100', base_unit: 'g', source: 'tfda', source_urls: [], looked_up_at: null, status: 'active', units: [], ingredients: [],
  nutrients: { energy: '353', protein: '7.1', fat: '0.9', saturated_fat: '0.2', trans_fat: '0', carbohydrate: '77.5', sugar: '0.1', sodium: '3', fiber: '0.5' },
}
let w: VueWrapper

beforeEach(() => {
  apiMock.mockReset()
  apiMock.mockResolvedValue(food)
})
afterEach(() => w.unmount())

describe('TFDAFoodView', () => {
  it('顯示名稱、俗名、分類、描述與每 100 g 九項營養，沒有寫入按鈕', async () => {
    w = mount(TFDAFoodView, { props: { id: 't1' }, global: { stubs: { RouterLink: RouterLinkStub } } })
    await flushPromises()
    expect(apiMock.mock.calls[0].slice(0, 2)).toEqual(['GET', '/v1/diet/foods/t1'])
    const t = w.text()
    for (const x of ['白米', '米飯', '大米', '穀物類', '稻米去殼後的產品', '每 100 g']) expect(t).toContain(x)
    for (const x of ['熱量', '蛋白質', '脂肪', '飽和脂肪', '反式脂肪', '碳水化合物', '糖', '鈉', '膳食纖維']) expect(t).toContain(x)
    expect(t).toContain('353')
    expect(t).toContain('77.5')
    for (const x of ['儲存', '封存', '刪除']) expect(t).not.toContain(x)
    expect(w.findAll('button')).toHaveLength(0)
  })

  it('返回連到食品資料庫', async () => {
    w = mount(TFDAFoodView, { props: { id: 't1' }, global: { stubs: { RouterLink: RouterLinkStub } } })
    await flushPromises()
    expect(w.findComponent(RouterLinkStub).props('to')).toBe('/settings/foods')
  })

  it('id 改變時重新載入', async () => {
    w = mount(TFDAFoodView, { props: { id: 't1' }, global: { stubs: { RouterLink: RouterLinkStub } } })
    await flushPromises()
    apiMock.mockResolvedValue({ ...food, id: 't2', name: '糙米' })
    await w.setProps({ id: 't2' })
    await flushPromises()
    expect(apiMock.mock.calls.at(-1)!.slice(0, 2)).toEqual(['GET', '/v1/diet/foods/t2'])
    expect(w.text()).toContain('糙米')
  })
})
