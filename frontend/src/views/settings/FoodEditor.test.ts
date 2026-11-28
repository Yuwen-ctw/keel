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

  it('組合加食材搜尋用 scope=all，選衛福部食品後單位選單只有 g', async () => {
    vi.useFakeTimers()
    try {
      const tfda = { ...noodle, id: 'f-t', owner: 'tfda', name: '白米', source: 'tfda', units: [] }
      apiMock.mockImplementation(async (m: string, path: string) => {
        if (m === 'GET' && path.startsWith('/v1/diet/foods?')) return { foods: [tfda] }
        return {}
      })
      await mountEditor()
      await w.find('select').setValue('recipe')
      await w.find('input[aria-label="搜尋食材"]').setValue('白')
      vi.advanceTimersByTime(300)
      await flushPromises()
      expect(String(apiMock.mock.calls.at(-1)![1])).toContain('scope=all')
      await w.find('button.fe-pick').trigger('click')
      expect([...w.findAll('[data-testid="ing-unit"] option')].map((o) => o.text())).toEqual(['g'])
    } finally {
      vi.useRealTimers()
    }
  })

  it('食材搜尋忽略過期回應，清空後晚到的回應不會回填，衛福部結果有標籤', async () => {
    vi.useFakeTimers()
    try {
      const resolvers: Record<string, (v: unknown) => void> = {}
      apiMock.mockImplementation((m: string, path: string) => {
        if (m === 'GET' && path.startsWith('/v1/diet/foods?')) return new Promise((r) => { resolvers[decodeURIComponent(path)] = r })
        return Promise.resolve({})
      })
      await mountEditor()
      await w.find('select').setValue('recipe')
      const input = w.find('input[aria-label="搜尋食材"]')
      await input.setValue('白')
      vi.advanceTimersByTime(300)
      await input.setValue('白米')
      vi.advanceTimersByTime(300)
      const t = { ...noodle, id: 'f-t', owner: 'tfda', name: '白米' }
      resolvers['/v1/diet/foods?q=白米&limit=8&scope=all']({ foods: [t] })
      await flushPromises()
      resolvers['/v1/diet/foods?q=白&limit=8&scope=all']({ foods: [{ ...noodle, id: 'f-x', name: '舊結果' }] })
      await flushPromises()
      expect(w.text()).toContain('白米')
      expect(w.text()).not.toContain('舊結果')
      expect(w.find('[data-testid="tfda-tag"]').text()).toBe('衛福部')
      await input.setValue('')
      await input.setValue('麵')
      vi.advanceTimersByTime(300)
      await input.setValue('')
      resolvers['/v1/diet/foods?q=麵&limit=8&scope=all']({ foods: [noodle] })
      await flushPromises()
      expect(w.findAll('button.fe-pick')).toHaveLength(0)
    } finally {
      vi.useRealTimers()
    }
  })

  it('選取食材後才到的舊回應不會回填結果；非衛福部食品沒有標籤', async () => {
    vi.useFakeTimers()
    try {
      let resolve!: (v: unknown) => void
      apiMock.mockImplementation((m: string, path: string) => {
        if (m === 'GET' && path.startsWith('/v1/diet/foods?')) return new Promise((r) => { resolve = r })
        return Promise.resolve({})
      })
      await mountEditor()
      await w.find('select').setValue('recipe')
      await w.find('input[aria-label="搜尋食材"]').setValue('麵')
      vi.advanceTimersByTime(300)
      resolve({ foods: [noodle] })
      await flushPromises()
      expect(w.find('[data-testid="tfda-tag"]').exists()).toBe(false)
      await w.find('button.fe-pick').trigger('click')
      // 選取後再送出新查詢，其回應在選取後才到
      await w.find('input[aria-label="搜尋食材"]').setValue('麵線')
      vi.advanceTimersByTime(300)
      await w.find('input[aria-label="搜尋食材"]').setValue('')
      resolve({ foods: [noodle] })
      await flushPromises()
      expect(w.findAll('button.fe-pick')).toHaveLength(0)
    } finally {
      vi.useRealTimers()
    }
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
