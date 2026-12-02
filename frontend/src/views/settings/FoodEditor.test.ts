import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
const push = vi.fn()
vi.mock('vue-router', () => ({ useRouter: () => ({ push, replace: push }) }))

import FoodEditor from './FoodEditor.vue'
import ReapplyPrompt from '../../components/ReapplyPrompt.vue'
import { resetReapplyQueue } from '../../lib/reapplyQueue'
import { btn, hasBtn } from './testHelpers'
import { ApiError } from '../../lib/api'

const nut = (energy = '0') => ({ energy, protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0' })
const noodle = {
  id: 'f-noodle', kind: 'food', name: '麵線', brand: '', base_amount: '100', base_unit: 'g', nutrients: nut('350'),
  source: 'label', source_urls: [], looked_up_at: null, status: 'active', units: [{ name: '把', amount: '60' }], ingredients: [],
}
const recipe = {
  id: 'f-r', kind: 'recipe', name: '肉醬麵', brand: '', base_amount: '1', base_unit: '份', nutrients: nut('210'),
  source: 'user', source_urls: [], looked_up_at: null, status: 'active', units: [],
  ingredients: [{ food_id: 'f-noodle', name: '麵線', quantity: '1', unit: '把' }],
}

const old = { ...noodle, id: 'f-old', name: '舊麵線', status: 'archived' }

let w: VueWrapper
let prompt: VueWrapper
let usage = 0
const calls = (m: string) => apiMock.mock.calls.filter((c) => c[0] === m)

beforeEach(() => {
  apiMock.mockReset()
  push.mockReset()
  usage = 0
  apiMock.mockImplementation(async (m: string, path: string) => {
    if (m === 'GET' && path === '/v1/diet/foods/f-r') return recipe
    if (m === 'GET' && path === '/v1/diet/foods/f-noodle') return noodle
    if (m === 'GET' && path === '/v1/diet/foods/f-old') return old
    if (m === 'GET' && path.endsWith('/usage')) return { entries: usage }
    if (m === 'GET' && path.startsWith('/v1/diet/foods')) return { foods: [noodle] }
    if (m === 'PUT') return recipe
    if (m === 'POST' && path.endsWith('/reapply')) return { id: 'e9', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-27', note: '' }
    return {}
  })
})
afterEach(() => {
  w.unmount()
  prompt.unmount()
  resetReapplyQueue()
  document.body.innerHTML = ''
})

async function mountEditor(id?: string) {
  const stubs = { DraftCard: { name: 'DraftCard', props: ['eventId'], template: '<div data-testid="dc">{{ eventId }}</div>' } }
  // 全域詢問視窗（正式環境在 AppShell）
  prompt = mount(ReapplyPrompt, { attachTo: document.body, global: { stubs } })
  w = mount(FoodEditor, {
    props: { id },
    attachTo: document.body,
    global: { stubs: { DraftCard: { name: 'DraftCard', props: ['eventId'], template: '<div data-testid="dc">{{ eventId }}</div>' } } },
  })
  await flushPromises()
}

describe('FoodEditor', () => {
  it('料理：食材單位下拉含該食材的基準單位與換算單位，並顯示即時計算值', async () => {
    await mountEditor('f-r')
    const opts = [...w.findAll('[data-testid="ing-unit"] option')].map((o) => o.text())
    expect(opts).toEqual(['g', '把'])
    expect(w.find('[data-testid="nutrient-energy"]').text()).toContain('210')
    expect(w.find('input[aria-label="熱量"]').exists()).toBe(false)
  })

  it('儲存後使用筆數 > 0 出現詢問，按「更新」呼叫 reapplyFood 並顯示草稿卡片', async () => {
    usage = 3
    await mountEditor('f-r')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(calls('PUT')).toHaveLength(1)
    expect(document.body.textContent).toContain('共有 3 筆紀錄使用此食物')
    btn('更新').click()
    await flushPromises()
    expect(calls('POST').some((c) => c[1] === '/v1/diet/foods/f-r/reapply')).toBe(true)
    expect(document.body.querySelector('[data-testid="dc"]')?.textContent).toBe('e9')
  })

  it('使用筆數為 0 不詢問，直接回列表', async () => {
    await mountEditor('f-r')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(hasBtn('更新')).toBe(false)
    expect(push).toHaveBeenCalledWith('/settings/foods')
  })

  it('種類選項只有「食品」「組合」，新增預設食品', async () => {
    await mountEditor()
    const sel = w.find('select')
    expect([...sel.findAll('option')].map((o) => o.text())).toEqual(['食品', '組合'])
    expect((sel.element as HTMLSelectElement).value).toBe('food')
  })

  async function pickFrom(scope: { find: VueWrapper['find'] }, q: string) {
    await scope.find('input[type="search"]').setValue(q)
    vi.advanceTimersByTime(300)
    await flushPromises()
  }

  it('組合加一項：開面板以 scope=all 搜尋，選衛福部食品後新增食材、關閉面板，單位選單只有 g', async () => {
    vi.useFakeTimers()
    try {
      const tfda = { ...noodle, id: 'f-t', owner: 'tfda', name: '白米', source: 'tfda', units: [] }
      apiMock.mockImplementation(async (m: string, path: string) => {
        if (m === 'GET' && path.startsWith('/v1/diet/foods?')) return { foods: [tfda], has_more: false }
        return {}
      })
      await mountEditor()
      await w.find('select').setValue('recipe')
      expect(w.find('input[type="search"]').exists()).toBe(false)
      await w.find('[data-testid="ing-add"]').trigger('click')
      await pickFrom(w, '白')
      expect(String(apiMock.mock.calls.at(-1)![1])).toContain('scope=all')
      expect(w.find('[data-testid="tfda-tag"]').text()).toBe('衛福部')
      await w.find('[data-testid="food-pick"]').trigger('click')
      expect(w.find('input[type="search"]').exists()).toBe(false)
      expect([...w.findAll('[data-testid="ing-unit"] option')].map((o) => o.text())).toEqual(['g'])
      expect((w.find('input[aria-label="白米 數量"]').element as HTMLInputElement).value).toBe('1')
    } finally {
      vi.useRealTimers()
    }
  })

  describe('組合替換食材', () => {
    const rice = { ...noodle, id: 'f-rice', name: '米粉', nutrients: nut('360'), units: [{ name: '把', amount: '50' }] }
    const oil = { ...noodle, id: 'f-oil', name: '橄欖油', base_unit: 'ml', nutrients: nut('880'), units: [] }
    function withSearch(list: object[]) {
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation(async (m: string, path: string) => {
        if (m === 'GET' && path.startsWith('/v1/diet/foods?')) return { foods: list, has_more: false }
        return base(m, path)
      })
    }

    it('同單位保留數量，單位選單改列新食品的單位，合計營養即時更新', async () => {
      vi.useFakeTimers()
      try {
        withSearch([rice])
        await mountEditor('f-r')
        expect(w.find('[data-testid="nutrient-energy"]').text()).toBe('210 kcal')
        await w.find('[data-testid="ing-replace"]').trigger('click')
        await pickFrom(w, '米')
        await w.find('[data-testid="food-pick"]').trigger('click')
        expect(w.text()).toContain('米粉')
        expect(w.text()).not.toContain('麵線')
        expect((w.find('input[aria-label="米粉 數量"]').element as HTMLInputElement).value).toBe('1')
        const unit = w.find('[data-testid="ing-unit"]')
        expect([...unit.findAll('option')].map((o) => o.text())).toEqual(['g', '把'])
        expect((unit.element as HTMLSelectElement).value).toBe('把')
        expect(w.find('[data-testid="nutrient-energy"]').text()).toBe('180 kcal')
        expect(w.find('input[aria-label="米粉 數量"]').attributes('data-review')).toBeUndefined()
        await w.find('form').trigger('submit')
        await flushPromises()
        expect(calls('PUT')[0][2].ingredients).toEqual([{ food_id: 'f-rice', quantity: '1', unit: '把' }])
      } finally {
        vi.useRealTimers()
      }
    })

    it('沒有原單位時改為 1 個基準單位並標示待確認，改單位後解除', async () => {
      vi.useFakeTimers()
      try {
        withSearch([oil])
        await mountEditor('f-r')
        await w.find('[data-testid="ing-replace"]').trigger('click')
        await pickFrom(w, '油')
        await w.find('[data-testid="food-pick"]').trigger('click')
        const qty = w.find('input[aria-label="橄欖油 數量"]')
        expect((qty.element as HTMLInputElement).value).toBe('1')
        expect((w.find('[data-testid="ing-unit"]').element as HTMLSelectElement).value).toBe('ml')
        expect(qty.attributes('data-review')).toBe('true')
        await vi.runAllTimersAsync()
        expect(document.activeElement).toBe(qty.element)
        await w.find('[data-testid="ing-unit"]').setValue('ml')
        expect(w.find('input[aria-label="橄欖油 數量"]').attributes('data-review')).toBeUndefined()
      } finally {
        vi.useRealTimers()
      }
    })

    it('取消替換或加一項時焦點回到觸發按鈕；選取後（不需確認）回到替換鈕', async () => {
      vi.useFakeTimers()
      try {
        withSearch([rice])
        await mountEditor('f-r')
        await w.find('[data-testid="ing-replace"]').trigger('click')
        btn('取消').click()
        await flushPromises()
        expect(document.activeElement).toBe(w.find('[data-testid="ing-replace"]').element)
        await w.find('[data-testid="ing-add"]').trigger('click')
        await w.find('input[type="search"]').trigger('keydown', { key: 'Escape' })
        await flushPromises()
        expect(document.activeElement).toBe(w.find('[data-testid="ing-add"]').element)
        await w.find('[data-testid="ing-replace"]').trigger('click')
        await pickFrom(w, '米')
        await w.find('[data-testid="food-pick"]').trigger('click')
        await flushPromises()
        expect(document.activeElement).toBe(w.find('[data-testid="ing-replace"]').element)
      } finally {
        vi.useRealTimers()
      }
    })

    it('儲存中替換鈕與加一項停用', async () => {
      let done!: (v: unknown) => void
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation((m: string, path: string) => (m === 'PUT' ? new Promise((r) => { done = r }) : base(m, path)))
      await mountEditor('f-r')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(w.find('[data-testid="ing-replace"]').attributes('disabled')).toBeDefined()
      expect(w.find('[data-testid="ing-add"]').attributes('disabled')).toBeDefined()
      done(recipe)
      await flushPromises()
    })

    it('替換面板不出現組合自己；與加一項同時只開一個', async () => {
      vi.useFakeTimers()
      try {
        withSearch([{ ...recipe }, rice])
        await mountEditor('f-r')
        await w.find('[data-testid="ing-replace"]').trigger('click')
        await pickFrom(w, '麵')
        expect(w.findAll('[data-testid="food-pick"]').map((b) => b.text())).toEqual(['米粉'])
        await w.find('[data-testid="ing-add"]').trigger('click')
        expect(w.findAll('input[type="search"]')).toHaveLength(1)
        await w.find('[data-testid="ing-replace"]').trigger('click')
        expect(w.findAll('input[type="search"]')).toHaveLength(1)
      } finally {
        vi.useRealTimers()
      }
    })
  })

  it('新增：種類為食品時顯示九項營養素輸入', async () => {
    await mountEditor()
    expect(w.find('input[aria-label="熱量"]').exists()).toBe(true)
    expect(w.findAll('[data-testid="ing-unit"]')).toHaveLength(0)
  })
  it('選「不更新」關閉詢問並回列表', async () => {
    usage = 2
    await mountEditor('f-r')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(push).not.toHaveBeenCalled()
    btn('不更新').click()
    await flushPromises()
    expect(calls('POST').some((c) => String(c[1]).endsWith('/reapply'))).toBe(false)
    expect(push).toHaveBeenCalledWith('/settings/foods')
  })

  it('封存需先確認：取消不呼叫 API，確認封存後呼叫 archive 並回列表', async () => {
    await mountEditor('f-r')
    await w.find('[data-testid="archive-open"]').trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('封存食物')
    expect(document.body.textContent).toContain('確定要封存「肉醬麵」？')
    expect(calls('POST')).toHaveLength(0)
    btn('取消').click()
    await flushPromises()
    expect(calls('POST')).toHaveLength(0)
    await w.find('[data-testid="archive-open"]').trigger('click')
    await flushPromises()
    btn('確認封存').click()
    await flushPromises()
    expect(calls('POST').map((c) => c[1])).toEqual(['/v1/diet/foods/f-r/archive'])
    expect(push).toHaveBeenCalledWith('/settings/foods')
  })

  it('已封存的食物：顯示「解除封存」不顯示「封存」，解除後回列表', async () => {
    await mountEditor('f-old')
    expect(w.find('[data-testid="archive-open"]').exists()).toBe(false)
    btn('解除封存').click()
    await flushPromises()
    expect(calls('POST').map((c) => c[1])).toEqual(['/v1/diet/foods/f-old/unarchive'])
    expect(push).toHaveBeenCalledWith('/settings/foods')
  })

  it('已封存的食物仍可儲存修改', async () => {
    await mountEditor('f-old')
    btn('儲存').click()
    await flushPromises()
    expect(calls('PUT').map((c) => c[1])).toEqual(['/v1/diet/foods/f-old'])
  })

  it('解除封存進行中按鈕停用', async () => {
    await mountEditor('f-old')
    let release!: () => void
    apiMock.mockImplementationOnce(() => new Promise<void>((r) => (release = r)))
    btn('解除封存').click()
    await flushPromises()
    expect(btn('解除封存').disabled).toBe(true)
    release()
    await flushPromises()
  })

  it('已封存的食物顯示「已封存」標示', async () => {
    await mountEditor('f-old')
    expect(w.find('[data-testid="archived-badge"]').text()).toBe('已封存')
    w.unmount()
    await mountEditor('f-r')
    expect(w.find('[data-testid="archived-badge"]').exists()).toBe(false)
  })

  it('刪除：確認後送 DELETE 並回列表；取消不呼叫', async () => {
    await mountEditor('f-r')
    btn('刪除').click()
    await flushPromises()
    expect(document.body.textContent).toContain('確定要刪除「肉醬麵」？')
    btn('取消').click()
    await flushPromises()
    expect(calls('DELETE')).toHaveLength(0)
    btn('刪除').click()
    await flushPromises()
    btn('確認刪除').click()
    await flushPromises()
    expect(calls('DELETE').map((c) => c[1])).toEqual(['/v1/diet/foods/f-r'])
    expect(push).toHaveBeenCalledWith('/settings/foods')
  })

  it('刪除失敗時顯示後端訊息、不回列表', async () => {
    await mountEditor('f-old')
    apiMock.mockImplementationOnce(async () => {
      throw new ApiError(409, 'conflict', '有組合使用此食物，無法刪除')
    })
    btn('刪除').click()
    await flushPromises()
    btn('確認刪除').click()
    await flushPromises()
    expect(document.body.querySelector('[role="alert"]')?.textContent).toContain('有組合使用此食物，無法刪除')
    expect(push).not.toHaveBeenCalled()
  })

  it('刪除失敗時確認視窗保持開啟並在視窗內顯示原因', async () => {
    await mountEditor('f-old')
    apiMock.mockImplementationOnce(async () => {
      throw new ApiError(409, 'conflict', '已有紀錄使用此食物，無法刪除')
    })
    btn('刪除').click()
    await flushPromises()
    btn('確認刪除').click()
    await flushPromises()
    expect(hasBtn('確認刪除')).toBe(true)
    expect(document.body.querySelector('[data-testid="delete-error"]')?.textContent).toBe('已有紀錄使用此食物，無法刪除')
  })

  it('刪除進行中按鈕停用', async () => {
    await mountEditor('f-r')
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

  it('新增食物時沒有刪除按鈕', async () => {
    await mountEditor()
    expect(hasBtn('刪除')).toBe(false)
  })

  it('使用中的食物沒有「解除封存」', async () => {
    await mountEditor('f-r')
    expect(hasBtn('解除封存')).toBe(false)
  })
})

describe('FoodEditor 查詢日期與參考網址', () => {
  const web = {
    ...noodle, id: 'f-web', name: '大杯拿鐵', source: 'official', looked_up_at: '2026-12-01T17:00:00Z',
    source_urls: ['https://www.example.com/menu/latte', 'https://db.example.org/item/1'],
  }
  beforeEach(() => {
    const base = apiMock.getMockImplementation()!
    apiMock.mockImplementation(async (m: string, path: string) =>
      m === 'GET' && path === '/v1/diet/foods/f-web' ? web : base(m, path))
  })

  it('食品頁來源行顯示查詢日期，並列出參考網址（target=_blank、rel=noopener noreferrer）', async () => {
    await mountEditor('f-web')
    expect(w.get('[data-testid="food-source"]').text()).toBe('品牌官網 2026/12/02')
    const links = w.findAll('[data-testid="source-url"]')
    expect(links.map((a) => a.attributes('href'))).toEqual(web.source_urls)
    expect(links.map((a) => a.text())).toEqual(['www.example.com', 'db.example.org'])
    for (const a of links) {
      expect(a.attributes('target')).toBe('_blank')
      expect(a.attributes('rel')).toBe('noopener noreferrer')
    }
  })

  it('沒有 source_urls 時不顯示網址區塊', async () => {
    await mountEditor('f-noodle')
    expect(w.get('[data-testid="food-source"]').text()).toBe('營養標示')
    expect(w.find('[data-testid="source-urls"]').exists()).toBe(false)
  })
})

describe('FoodEditor 參考網址的協定', () => {
  it('只把 http、https 網址渲染成連結，其他不顯示', async () => {
    const bad = {
      ...noodle, id: 'f-bad', source: 'database', looked_up_at: null,
      source_urls: ['javascript:alert(1)', 'https://ok.example.com/a', 'data:text/html,x'],
    }
    const base = apiMock.getMockImplementation()!
    apiMock.mockImplementation(async (m: string, path: string) =>
      m === 'GET' && path === '/v1/diet/foods/f-bad' ? bad : base(m, path))
    await mountEditor('f-bad')
    expect(w.findAll('[data-testid="source-url"]').map((a) => a.attributes('href'))).toEqual(['https://ok.example.com/a'])
    expect(w.html()).not.toContain('javascript:')
  })
})

describe('FoodEditor 回到列表保留篩選', () => {
  afterEach(() => window.history.replaceState(null, ''))

  it('上一頁是食品列表時，儲存後回到原本的關鍵字與標籤', async () => {
    window.history.replaceState({ back: '/settings/foods?q=%E6%8B%BF%E9%90%B5&tag=web' }, '')
    await mountEditor('f-r')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(push).toHaveBeenLastCalledWith('/settings/foods?q=%E6%8B%BF%E9%90%B5&tag=web')
  })

  it('上一頁不是食品列表時回到列表本身', async () => {
    window.history.replaceState({ back: '/chat' }, '')
    await mountEditor('f-r')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(push).toHaveBeenLastCalledWith('/settings/foods')
  })
})
