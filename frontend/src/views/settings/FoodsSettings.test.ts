import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))

import FoodsSettings from './FoodsSettings.vue'

const nut = { energy: '100', protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0' }
const food = (id: string, name: string, status = 'active') => ({
  id, kind: 'packaged', name, brand: '', base_amount: '100', base_unit: 'g', nutrients: nut,
  source: 'label', source_urls: [], looked_up_at: null, status, units: [], ingredients: [],
})

let w: VueWrapper
let archived: ReturnType<typeof food>[]
const archivedCalls = () => apiMock.mock.calls.filter((c) => String(c[1]).includes('archived=1'))
const toggle = () => w.find('[data-testid="archived-toggle"]')

beforeEach(() => {
  apiMock.mockReset()
  sessionStorage.clear()
  archived = [food('f2', '舊燕麥', 'archived')]
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.includes('archived=1')) return { foods: archived }
    return { foods: [food('f1', '燕麥奶')] }
  })
})
afterEach(() => w.unmount())

async function mountPage() {
  w = mount(FoodsSettings, { global: { stubs: { RouterLink: RouterLinkStub } } })
  await flushPromises()
}

describe('FoodsSettings 已封存', () => {
  it('預設收合，不載入已封存', async () => {
    await mountPage()
    expect(toggle().attributes('aria-expanded')).toBe('false')
    expect(archivedCalls()).toHaveLength(0)
    expect(w.text()).not.toContain('舊燕麥')
  })

  it('展開後載入並列出，連到編輯頁', async () => {
    await mountPage()
    await toggle().trigger('click')
    await flushPromises()
    expect(toggle().attributes('aria-expanded')).toBe('true')
    expect(archivedCalls()).toHaveLength(1)
    const link = w.findAllComponents(RouterLinkStub).find((l) => l.text().includes('舊燕麥'))!
    expect(link.props('to')).toBe('/settings/foods/f2')
  })

  it('展開狀態在重新進入頁面後保留', async () => {
    await mountPage()
    await toggle().trigger('click')
    await flushPromises()
    w.unmount()
    await mountPage()
    expect(toggle().attributes('aria-expanded')).toBe('true')
    expect(w.text()).toContain('舊燕麥')
  })

  it('沒有已封存的食物時顯示「無已封存的食物」', async () => {
    archived = []
    await mountPage()
    await toggle().trigger('click')
    await flushPromises()
    expect(w.text()).toContain('無已封存的食物')
  })

  it('展開時搜尋也套用到已封存', async () => {
    vi.useFakeTimers()
    try {
      await mountPage()
      await toggle().trigger('click')
      await flushPromises()
      await w.find('input[type="search"]').setValue('燕')
      vi.advanceTimersByTime(300)
      await flushPromises()
      expect(archivedCalls().at(-1)![1]).toContain('q=%E7%87%95')
    } finally {
      vi.useRealTimers()
    }
  })
})
