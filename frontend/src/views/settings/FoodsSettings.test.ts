import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
const routerReplace = vi.fn(async () => {})
const route = { query: {} as Record<string, string> }
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn(), replace: routerReplace }) }))

import FoodsSettings from './FoodsSettings.vue'

const nut = { energy: '100', protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0' }
const food = (id: string, name: string, status = 'active') => ({
  id, kind: 'food', owner: 'me', aliases: '', category: '', description: '', name, brand: '', base_amount: '100', base_unit: 'g', nutrients: nut,
  source: 'label', looked_up_at: null, status, units: [], ingredients: [],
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

const tfdaFood = {
  ...food('t1', '燕麥片'), owner: 'tfda', source: 'tfda', category: '穀物類',
}
const foodCalls = () => apiMock.mock.calls.filter((c) => String(c[1]).startsWith('/v1/diet/foods') && !String(c[1]).includes('archived=1'))

describe('FoodsSettings 搜尋衛福部食品', () => {
  it('初始列表 scope=mine（不帶 scope）；搜尋後 scope=all，衛福部結果有標籤並連到唯讀檢視', async () => {
    vi.useFakeTimers()
    try {
      apiMock.mockImplementation(async (_m: string, path: string) => {
        if (path.includes('archived=1')) return { foods: [] }
        if (path.includes('scope=all')) return { foods: [food('f1', '燕麥奶'), tfdaFood] }
        return { foods: [food('f1', '燕麥奶')] }
      })
      await mountPage()
      expect(String(foodCalls()[0][1])).not.toContain('scope=all')
      await w.find('input[type="search"]').setValue('燕麥')
      vi.advanceTimersByTime(300)
      await flushPromises()
      expect(String(foodCalls().at(-1)![1])).toContain('scope=all')
      expect(w.find('[data-testid="tfda-tag"]').text()).toBe('衛福部')
      const link = w.findAllComponents(RouterLinkStub).find((l) => l.text().includes('燕麥片'))!
      expect(link.props('to')).toBe('/settings/foods/tfda/t1')
      const mine = w.findAllComponents(RouterLinkStub).find((l) => l.text().includes('燕麥奶'))!
      expect(mine.props('to')).toBe('/settings/foods/f1')
    } finally {
      vi.useRealTimers()
    }
  })
})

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

describe('FoodsSettings 載入更多', () => {
  it('has_more 時顯示載入更多，按下後以 offset=20 追加到對應分組', async () => {
    vi.useFakeTimers()
    try {
      const first = Array.from({ length: 20 }, (_, i) => food(`m${i}`, `燕麥${i}`))
      apiMock.mockImplementation(async (_m: string, path: string) => {
        if (path.includes('archived=1')) return { foods: [] }
        if (path.includes('offset=20')) return { foods: [tfdaFood], has_more: false }
        return { foods: first, has_more: true }
      })
      await mountPage()
      await w.find('input[type="search"]').setValue('燕麥')
      vi.advanceTimersByTime(300)
      await flushPromises()
      expect(w.findAll('[data-testid="food-row"]')).toHaveLength(20)
      await w.find('[data-testid="food-load-more"]').trigger('click')
      await flushPromises()
      expect(String(foodCalls().at(-1)![1])).toContain('offset=20')
      expect(w.findAll('[data-testid="food-row"]')).toHaveLength(21)
      expect(w.find('section[aria-label="衛福部食品"]').text()).toContain('燕麥片')
      expect(w.find('[data-testid="food-load-more"]').exists()).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })

  it('關鍵字為空時也能載入更多（scope mine，不帶 scope）', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.includes('offset=1')) return { foods: [food('m99', '最後一筆')], has_more: false }
      return { foods: [food('f1', '燕麥奶')], has_more: true }
    })
    await mountPage()
    expect(String(foodCalls()[0][1])).toBe('/v1/diet/foods?limit=20')
    await w.find('[data-testid="food-load-more"]').trigger('click')
    await flushPromises()
    expect(String(foodCalls().at(-1)![1])).toBe('/v1/diet/foods?limit=20&offset=1')
    expect(w.text()).toContain('最後一筆')
  })

  it('載入更多失敗顯示錯誤、清單保留', async () => {
    let n = 0
    apiMock.mockImplementation(async () => {
      if (n++ === 0) return { foods: [food('f1', '燕麥奶')], has_more: true }
      throw new Error('斷線')
    })
    await mountPage()
    await w.find('[data-testid="food-load-more"]').trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').text()).toContain('連線失敗，請稍後再試')
    expect(w.findAll('[data-testid="food-row"]')).toHaveLength(1)
  })
})

describe('FoodsSettings 重查', () => {
  it('重查期間保留舊清單，不顯示載入中', async () => {
    vi.useFakeTimers()
    try {
      let resolve!: (v: unknown) => void
      apiMock.mockImplementation((_m: string, path: string) => {
        if (path.includes('q=')) return new Promise((r) => { resolve = r })
        return Promise.resolve({ foods: [food('f1', '燕麥奶')], has_more: false })
      })
      await mountPage()
      await w.find('input[type="search"]').setValue('燕')
      vi.advanceTimersByTime(300)
      await flushPromises()
      expect(w.text()).not.toContain('載入中')
      expect(w.findAll('[data-testid="food-row"]')).toHaveLength(1)
      resolve({ foods: [food('f9', '燕麥片')], has_more: false })
      await flushPromises()
      expect(w.text()).toContain('燕麥片')
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('FoodsSettings 關鍵字與網址', () => {
  afterEach(() => {
    route.query = {}
    routerReplace.mockClear()
  })

  it('網址帶 q 時以該關鍵字搜尋（含衛福部）', async () => {
    route.query = { q: '紫米' }
    await mountPage()
    expect((w.get('input[type="search"]').element as HTMLInputElement).value).toBe('紫米')
    const first = foodCalls()[0][1] as string
    expect(first).toContain(`q=${encodeURIComponent('紫米')}`)
    expect(first).toContain('scope=all')
    expect(foodCalls()).toHaveLength(1)
  })

  it('輸入關鍵字時同步到網址，清空時移除', async () => {
    await mountPage()
    await w.get('input[type="search"]').setValue(' 燕麥 ')
    expect(routerReplace).toHaveBeenLastCalledWith({ query: { q: '燕麥' } })
    await w.get('input[type="search"]').setValue('')
    expect(routerReplace).toHaveBeenLastCalledWith({ query: {} })
  })
})

describe('FoodsSettings 來源標籤', () => {
  afterEach(() => {
    route.query = {}
    routerReplace.mockClear()
  })
  const tags = () => w.findAll('[data-testid="food-tag"]')
  const tagBtn = (label: string) => tags().find((b) => b.text() === label)!
  const pressed = () => tags().filter((b) => b.attributes('aria-pressed') === 'true').map((b) => b.text())

  it('顯示標籤列：全部、網路查詢、營養標示、模型估算、自訂食品、衛福部、自訂組合，預設全部', async () => {
    await mountPage()
    expect(tags().map((b) => b.text())).toEqual(['全部', '網路查詢', '營養標示', '模型估算', '自訂食品', '衛福部', '自訂組合'])
    expect(pressed()).toEqual(['全部'])
    expect(String(foodCalls()[0][1])).not.toContain('tag=')
  })

  it('點「網路查詢」以 tag=web 重查，網址加上 ?tag=web', async () => {
    await mountPage()
    await tagBtn('網路查詢').trigger('click')
    await flushPromises()
    expect(String(foodCalls().at(-1)![1])).toContain('tag=web')
    expect(pressed()).toEqual(['網路查詢'])
    expect(routerReplace).toHaveBeenLastCalledWith({ query: { tag: 'web' } })
  })

  it('再點已選的標籤回到全部，網址移除 tag', async () => {
    await mountPage()
    await tagBtn('自訂組合').trigger('click')
    await flushPromises()
    await tagBtn('自訂組合').trigger('click')
    await flushPromises()
    expect(pressed()).toEqual(['全部'])
    expect(String(foodCalls().at(-1)![1])).not.toContain('tag=')
    expect(routerReplace).toHaveBeenLastCalledWith({ query: {} })
  })

  it('從網址 ?tag=recipe&q=湯 進入時，標籤與關鍵字都還原', async () => {
    route.query = { tag: 'recipe', q: '湯' }
    await mountPage()
    expect(pressed()).toEqual(['自訂組合'])
    expect((w.get('input[type="search"]').element as HTMLInputElement).value).toBe('湯')
    const first = String(foodCalls()[0][1])
    expect(first).toContain('tag=recipe')
    expect(first).toContain(`q=${encodeURIComponent('湯')}`)
    expect(foodCalls()).toHaveLength(1)
  })

  it('關鍵字與標籤一起同步到網址', async () => {
    route.query = { tag: 'label' }
    await mountPage()
    await w.get('input[type="search"]').setValue('燕麥')
    expect(routerReplace).toHaveBeenLastCalledWith({ query: { q: '燕麥', tag: 'label' } })
  })

  it('不合法的 tag 查詢參數視為全部，請求不帶 tag', async () => {
    route.query = { tag: 'foo' }
    await mountPage()
    expect(pressed()).toEqual(['全部'])
    expect(String(foodCalls()[0][1])).not.toContain('tag=')
  })

  it('選了標籤後載入更多帶同一個 tag', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.includes('offset=1')) return { foods: [food('m99', '最後一筆')], has_more: false }
      return { foods: [food('f1', '燕麥奶')], has_more: true }
    })
    await mountPage()
    await tagBtn('營養標示').trigger('click')
    await flushPromises()
    await w.find('[data-testid="food-load-more"]').trigger('click')
    await flushPromises()
    const last = String(foodCalls().at(-1)![1])
    expect(last).toContain('offset=1')
    expect(last).toContain('tag=label')
  })

  it('篩選結果為空顯示「無符合的食物」', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.includes('tag=estimate')) return { foods: [] }
      return { foods: [food('f1', '燕麥奶')] }
    })
    await mountPage()
    await tagBtn('模型估算').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('無符合的食物')
  })

  it('已封存區塊的請求不帶 tag', async () => {
    route.query = { tag: 'web' }
    await mountPage()
    await toggle().trigger('click')
    await flushPromises()
    expect(archivedCalls().length).toBeGreaterThan(0)
    for (const c of archivedCalls()) expect(String(c[1])).not.toContain('tag=')
  })
})

describe('FoodsSettings 來源與查詢日期', () => {
  it('網路來源且有日期的食品副標為「網路查詢 2026/12/02」', async () => {
    apiMock.mockImplementation(async () => ({
      foods: [{ ...food('f1', '大杯拿鐵'), source: 'web', looked_up_at: '2026-12-01T17:00:00Z' }],
    }))
    await mountPage()
    expect(w.get('[data-testid="food-row"] .st-sub').text()).toContain('網路查詢 2026/12/02')
  })

  it('自訂組合的副標不顯示來源（組合的來源固定是自訂，與分組名稱重複）', async () => {
    apiMock.mockImplementation(async () => ({
      foods: [{ ...food('r1', '蛋炒飯'), kind: 'recipe', source: 'user' }],
    }))
    await mountPage()
    const sub = w.get('[data-testid="food-row"] .st-sub').text()
    expect(sub).toContain('kcal')
    expect(sub).not.toContain('自訂食品')
  })

  it('模型估算的食品副標顯示「模型估算」且沒有日期', async () => {
    apiMock.mockImplementation(async () => ({
      foods: [{ ...food('f1', '滷肉飯'), source: 'estimate', looked_up_at: '2026-12-01T17:00:00Z' }],
    }))
    await mountPage()
    const sub = w.get('[data-testid="food-row"] .st-sub').text()
    expect(sub).toContain('模型估算')
    expect(sub).not.toMatch(/\d{4}\/\d{2}\/\d{2}/)
  })
})

describe('FoodsSettings 網址中不合法的標籤', () => {
  afterEach(() => {
    route.query = {}
    routerReplace.mockClear()
  })
  it('掛載時把不合法的 tag 從網址移除，保留關鍵字', async () => {
    route.query = { tag: 'foo', q: '湯' }
    await mountPage()
    expect(routerReplace).toHaveBeenCalledWith({ query: { q: '湯' } })
  })
  it('網址的 tag 合法時不改寫網址', async () => {
    route.query = { tag: 'web' }
    await mountPage()
    expect(routerReplace).not.toHaveBeenCalled()
  })
})
