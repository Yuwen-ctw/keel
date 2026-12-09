import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
// 食品快取改為每個測試各自的記憶體表：引用中的食品不另外發請求，測試之間不互相影響
vi.mock('../lib/foodCache', async () => {
  const { reactive } = await import('vue')
  const foods = reactive(new Map<string, unknown>())
  return {
    foods,
    cachedFood: (id: string) => foods.get(id),
    loadFood: async (id: string) => foods.get(id) ?? null,
    rememberFood: (f: { id: string }) => foods.set(f.id, f),
  }
})

import * as foodCache from '../lib/foodCache'
import MealForm, { type MealSnapshot } from './MealForm.vue'
import FoodSearchList from './FoodSearchList.vue'
import { STALE_MESSAGE, useManualCreate } from '../lib/manualCreate'
import type { Food } from '../lib/diet'
import { ApiError } from '../lib/api'
import type { DietEntry, EventDoc } from '../lib/events'

const nut = (energy: string) => ({
  energy, protein: '10', fat: '5', saturated_fat: '1', trans_fat: '0', carbohydrate: '40', sugar: '3', sodium: '200', fiber: '2',
})
const entry = (over: Partial<DietEntry> = {}): DietEntry => ({
  id: 'm1', eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name: '牛肉麵', food_id: 'f1',
  quantity: '1', unit: '碗', nutrients: nut('650'), source: 'food', note: '', ...over,
})
const field = (w: ReturnType<typeof mount>, name: string) => w.find(`[name="${name}"]`)
beforeEach(() => {
  ;(foodCache as unknown as { foods: Map<string, unknown> }).foods.clear()
})

describe('MealForm', () => {
  beforeEach(() => {
    apiMock.mockReset()
  })

  it('有 food_id：營養素 disabled，取消引用後可編輯，set 含 food_id null 與 nutrients', async () => {
    apiMock.mockResolvedValue({ id: 'new' })
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' } })
    expect(w.text()).toContain('依食品資料庫計算')
    expect(field(w, 'nutrient_energy').attributes('disabled')).toBeDefined()
    await w.find('[data-testid="food-chip"] button').trigger('click')
    const e = field(w, 'nutrient_energy')
    expect(e.attributes('disabled')).toBeUndefined()
    await e.setValue('700')
    await w.find('form').trigger('submit')
    await flushPromises()
    const post = apiMock.mock.calls.find((c) => c[0] === 'POST' && c[1] === '/v1/events')!
    const set = post[2].payload.diet.amendments[0].set
    expect(set.nutrients.energy).toBe('700')
    expect(set.food_id).toBeNull()
    expect(post[2].payload.diet.amendments[0].target_id).toBe('m1')
  })

  it('posted：依序呼叫建立與確認', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => (path === '/v1/events' ? { id: 'ev9' } : {}))
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' } })
    await field(w, 'name').setValue('雞肉麵')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(apiMock.mock.calls.map((c) => `${c[0]} ${c[1]}`)).toEqual(['POST /v1/events', 'POST /v1/events/ev9/confirm'])
    const body = apiMock.mock.calls[0][2]
    expect(body.kind).toBe('meal_amendment')
    expect(body.payload.diet.amendments[0].set).toEqual({ name: '雞肉麵' })
    expect(w.emitted('saved')).toBeTruthy()
  })

  it('posted：作廢需先確認，確認後建立 void 修改並立即確認，emit saved', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => (path === '/v1/events' ? { id: 'ev7' } : {}))
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' }, attachTo: document.body })
    await w.find('[data-testid="void-open"]').trigger('click')
    expect(apiMock).not.toHaveBeenCalled()
    document.querySelector<HTMLElement>('[data-testid="void-confirm"]')!.click()
    await flushPromises()
    expect(apiMock.mock.calls.map((c) => `${c[0]} ${c[1]}`)).toEqual(['POST /v1/events', 'POST /v1/events/ev7/confirm'])
    const body = apiMock.mock.calls[0][2]
    expect(body.kind).toBe('meal_amendment')
    expect(body.payload.diet.amendments).toEqual([{ target_id: 'm1', void: true }])
    expect(w.emitted('saved')).toBeTruthy()
    w.unmount()
  })

  it('posted：作廢 confirm 失敗顯示錯誤、不 emit saved，重試沿用同一草稿', async () => {
    apiMock
      .mockResolvedValueOnce({ id: 'ev7' })
      .mockRejectedValueOnce(new ApiError(409, 'conflict', '修改目標已被作廢'))
      .mockResolvedValueOnce({})
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' }, attachTo: document.body })
    await w.find('[data-testid="void-open"]').trigger('click')
    document.querySelector<HTMLElement>('[data-testid="void-confirm"]')!.click()
    await flushPromises()
    expect(w.find('[role="alert"]').text()).toContain('修改目標已被作廢')
    expect(w.emitted('saved')).toBeFalsy()
    await w.find('[data-testid="void-open"]').trigger('click')
    document.querySelector<HTMLElement>('[data-testid="void-confirm"]')!.click()
    await flushPromises()
    expect(apiMock.mock.calls.filter((c) => c[1] === '/v1/events')).toHaveLength(1)
    expect(w.emitted('saved')).toBeTruthy()
    w.unmount()
  })

  it('draft 模式沒有作廢按鈕', () => {
    const w = mount(MealForm, { props: { entry: entry(), mode: 'draft' } })
    expect(w.find('[data-testid="void-open"]').exists()).toBe(false)
  })

  it('posted：confirm 失敗顯示錯誤、不 emit saved', async () => {
    apiMock
      .mockResolvedValueOnce({ id: 'ev9' })
      .mockRejectedValueOnce(new ApiError(409, 'conflict', '修改目標已被作廢'))
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' } })
    await field(w, 'name').setValue('雞肉麵')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(w.find('[role="alert"]').text()).toContain('修改目標已被作廢')
    expect(w.emitted('saved')).toBeFalsy()
  })

  it('draft：PUT 整份 payload，保留 new_foods，改營養素時清掉 food_ref 並設 source=user', async () => {
    apiMock.mockResolvedValue({})
    const event: EventDoc = {
      id: 'e1', kind: 'meal', status: 'draft', occurred_on: '2026-11-26', note: '', source: { type: 'chat', ref: 'c1' },
      payload: {
        diet: {
          entries: [entry({ id: 'a', food_id: null, food_ref: 'ref:n', source: 'food' }), entry({ id: 'b', name: '豆漿' })],
          new_foods: [{ ref: 'n', save: true, food: { name: '牛肉麵', brand: '' } }],
        },
      },
    }
    const w = mount(MealForm, { props: { entry: event.payload!.diet!.entries![0], mode: 'draft', event, index: 0 } })
    await w.find('[data-testid="food-chip"] button').trigger('click')
    await field(w, 'nutrient_energy').setValue('700')
    await w.find('form').trigger('submit')
    await flushPromises()
    const [method, path, body] = apiMock.mock.calls[0]
    expect(`${method} ${path}`).toBe('PUT /v1/events/e1')
    expect(body.kind).toBe('meal')
    expect(body.payload.diet.new_foods).toHaveLength(1)
    const a = body.payload.diet.entries[0]
    expect(a.nutrients.energy).toBe('700')
    expect(a.food_id).toBeNull()
    expect(a.food_ref).toBeNull()
    expect(a.source).toBe('user')
    expect(body.payload.diet.entries[1].name).toBe('豆漿')
    expect(w.emitted('saved')).toBeTruthy()
  })

  it('posted：清空原本有的數量或單位，顯示欄位錯誤、不呼叫 API', async () => {
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' } })
    await field(w, 'quantity').setValue('')
    await field(w, 'unit').setValue('')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(apiMock).not.toHaveBeenCalled()
    expect(w.findAll('[role="alert"]').map((a) => a.text()).join()).toContain('請輸入數量')
    expect(w.text()).toContain('請輸入單位')
    expect(w.emitted('saved')).toBeFalsy()
  })

  it('posted：沒有變更時不呼叫 API，直接 saved', async () => {
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' } })
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(apiMock).not.toHaveBeenCalled()
    expect(w.emitted('saved')).toHaveLength(1)
  })

  it('posted：confirm 失敗後重試只確認同一個草稿（只有一次 POST）', async () => {
    apiMock
      .mockResolvedValueOnce({ id: 'ev9' })
      .mockRejectedValueOnce(new ApiError(409, 'conflict', '修改目標已被作廢'))
      .mockResolvedValueOnce({})
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' } })
    await field(w, 'name').setValue('雞肉麵')
    await w.find('form').trigger('submit')
    await flushPromises()
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(apiMock.mock.calls.map((c) => `${c[0]} ${c[1]}`)).toEqual([
      'POST /v1/events',
      'POST /v1/events/ev9/confirm',
      'POST /v1/events/ev9/confirm',
    ])
    expect(w.emitted('saved')).toHaveLength(1)
  })

  it('posted：失敗後改了欄位再重試，先 PUT 新內容到同一草稿再確認', async () => {
    apiMock
      .mockResolvedValueOnce({ id: 'ev9' })
      .mockRejectedValueOnce(new ApiError(409, 'conflict', 'x'))
      .mockResolvedValue({})
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' } })
    await field(w, 'name').setValue('雞肉麵')
    await w.find('form').trigger('submit')
    await flushPromises()
    await field(w, 'name').setValue('魚肉麵')
    await w.find('form').trigger('submit')
    await flushPromises()
    const calls = apiMock.mock.calls
    expect(calls.map((c) => `${c[0]} ${c[1]}`)).toEqual([
      'POST /v1/events',
      'POST /v1/events/ev9/confirm',
      'PUT /v1/events/ev9',
      'POST /v1/events/ev9/confirm',
    ])
    expect(calls[2][2].payload.diet.amendments[0].set).toEqual({ name: '魚肉麵' })
  })
  const draftEvent = (entries: DietEntry[]): EventDoc => ({
    id: 'e1', kind: 'meal', status: 'draft', occurred_on: '2026-11-26', note: '', source: { type: 'chat', ref: 'c1' },
    payload: { diet: { entries, new_foods: [] } },
  })

  it('draft：沒有食物的紀錄改份量（單位不變），九項營養素依新舊份量等比例換算', async () => {
    apiMock.mockResolvedValue({})
    const event = draftEvent([entry({ food_id: null, quantity: '3', unit: '片', source: 'estimate' })])
    const w = mount(MealForm, { props: { entry: event.payload!.diet!.entries![0], mode: 'draft', event, index: 0 } })
    await field(w, 'quantity').setValue('1')
    await w.find('form').trigger('submit')
    await flushPromises()
    const a = apiMock.mock.calls[0][2].payload.diet.entries[0]
    expect(a.quantity).toBe('1')
    expect(a.nutrients).toEqual({
      energy: '216.6667', protein: '3.3333', fat: '1.6667', saturated_fat: '0.3333', trans_fat: '0',
      carbohydrate: '13.3333', sugar: '1', sodium: '66.6667', fiber: '0.6667',
    })
    expect(a.source).toBe('estimate')
  })

  it('draft：沒有食物的紀錄改份量同時改單位，不換算營養素', async () => {
    apiMock.mockResolvedValue({})
    const event = draftEvent([entry({ food_id: null, quantity: '1', unit: '碗' })])
    const w = mount(MealForm, { props: { entry: event.payload!.diet!.entries![0], mode: 'draft', event, index: 0 } })
    await field(w, 'quantity').setValue('2')
    await field(w, 'unit').setValue('盤')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(apiMock.mock.calls[0][2].payload.diet.entries[0].nutrients.energy).toBe('650')
  })

  it('draft：手動改過營養素時，以手動值為準，不換算', async () => {
    apiMock.mockResolvedValue({})
    const event = draftEvent([entry({ food_id: null, quantity: '1', unit: '碗' })])
    const w = mount(MealForm, { props: { entry: event.payload!.diet!.entries![0], mode: 'draft', event, index: 0 } })
    await field(w, 'quantity').setValue('2')
    await field(w, 'nutrient_energy').setValue('900')
    await w.find('form').trigger('submit')
    await flushPromises()
    const a = apiMock.mock.calls[0][2].payload.diet.entries[0]
    expect(a.nutrients.energy).toBe('900')
    expect(a.nutrients.protein).toBe('10')
  })

  it('draft：改第一筆的日期時，occurred_on 改為該筆的台北日期；改其他筆不變', async () => {
    apiMock.mockResolvedValue({})
    const event = draftEvent([entry({ id: 'a' }), entry({ id: 'b', name: '豆漿' })])
    const w = mount(MealForm, { props: { entry: event.payload!.diet!.entries![0], mode: 'draft', event, index: 0 } })
    await field(w, 'eaten_at').setValue('2026-11-25T23:30')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(apiMock.mock.calls[0][2].occurred_on).toBe('2026-11-25')

    apiMock.mockClear()
    const w2 = mount(MealForm, { props: { entry: event.payload!.diet!.entries![1], mode: 'draft', event, index: 1 } })
    await field(w2, 'eaten_at').setValue('2026-11-24T08:00')
    await w2.find('form').trigger('submit')
    await flushPromises()
    expect(apiMock.mock.calls[0][2].occurred_on).toBe('2026-11-26')
  })

  it('posted：確認回應遺失後改內容再存、上一次其實已生效：提示並 emit saved', async () => {
    const { notice } = await import('../lib/notice')
    apiMock.mockImplementation(async (method: string, path: string) => {
      if (method === 'POST' && path === '/v1/events') return { id: 'ev1' }
      if (path === '/v1/events/ev1/confirm') throw new Error('network')
      if (method === 'PUT') throw new ApiError(409, 'conflict', '只有草稿可以修改或作廢')
      if (method === 'GET') return { id: 'ev1', status: 'confirmed' }
      return {}
    })
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' } })
    await field(w, 'name').setValue('牛肉湯麵')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(w.emitted('saved')).toBeFalsy()
    await field(w, 'name').setValue('紅燒牛肉麵')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(w.emitted('saved')).toBeTruthy()
    expect(notice.value).toContain('上一次的修改已生效')
  })

  describe('有拆解明細的紀錄', () => {
    const cnut = (energy: string, protein = '1') => ({
      energy, protein, fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
    })
    const comps = () => [
      { id: 'c1', name: '高麗菜', food_id: 't1', food_name: '高麗菜', owner: 'tfda' as const, quantity: '150', unit: 'g', nutrients: cnut('34.5', '1.5'), source: 'tfda' },
      { id: 'c2', name: '沙拉油', food_id: null, food_name: null, owner: null, quantity: '10', unit: 'g', nutrients: cnut('88.4', '0'), source: 'estimate' },
    ]
    const dish = (over: Partial<DietEntry> = {}): DietEntry => entry({
      name: '炒高麗菜', food_id: null, quantity: '1', unit: '盤', nutrients: cnut('122.9', '1.5'), source: 'breakdown', components: comps(), ...over,
    })
    const commitBody = () => apiMock.mock.calls.find((c) => c[0] === 'POST' && c[1] === '/v1/events')![2]

    it('posted：切回營養素、不改數字就儲存，set 帶合計營養與 components: []', async () => {
      apiMock.mockImplementation(async (_m: string, path: string) => (path === '/v1/events' ? { id: 'ev9' } : {}))
      const w = mount(MealForm, { props: { entry: dish(), mode: 'posted' } })
      await w.findAll('.mode button').find((b) => b.text() === '營養素')!.trigger('click')
      expect((w.find('[name="nutrient_energy"]').element as HTMLInputElement).value).toBe('122.9')
      await w.find('form').trigger('submit')
      await flushPromises()
      const set = commitBody().payload.diet.amendments[0].set
      expect(set.components).toEqual([])
      expect(set.nutrients.energy).toBe('122.9')
    })

    it('明細有未完成的列時儲存：明細區顯示可讀的原因，不送出', async () => {
      const w = mount(MealForm, { props: { entry: dish(), mode: 'posted' } })
      await w.findAll('[data-testid="component-row"]')[0].find('input').setValue('')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(w.text()).toContain('明細尚未完成，請先修正')
      expect(w.text()).not.toContain('invalid')
      expect(apiMock).not.toHaveBeenCalled()
    })

    it('顯示明細編輯、不顯示營養素欄位', () => {
      const w = mount(MealForm, { props: { entry: dish(), mode: 'posted' } })
      expect(w.findAll('[data-testid="component-row"]')).toHaveLength(2)
      expect(w.find('[name="nutrient_energy"]').exists()).toBe(false)
    })

    it('posted：明細的後端錯誤顯示在明細區', async () => {
      apiMock.mockRejectedValue(new ApiError(400, 'invalid', '用量不正確', 'diet.amendments[0].set.components[0].quantity'))
      const w = mount(MealForm, { props: { entry: dish(), mode: 'posted' } })
      await w.findAll('[data-testid="component-row"]')[0].find('input').setValue('300')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(w.find('.mode-panel').text()).toContain('用量不正確')
    })

    it('posted：修改明細用量後送出 set.components，不帶 nutrients', async () => {
      apiMock.mockImplementation(async (_m: string, path: string) => (path === '/v1/events' ? { id: 'ev9' } : {}))
      const w = mount(MealForm, { props: { entry: dish(), mode: 'posted' } })
      await w.findAll('[data-testid="component-row"]')[0].find('input').setValue('300')
      await w.find('form').trigger('submit')
      await flushPromises()
      const set = commitBody().payload.diet.amendments[0].set
      expect(set.nutrients).toBeUndefined()
      expect(set.components).toHaveLength(2)
      expect(set.components[0]).toEqual({ id: 'c1', name: '高麗菜', food_id: 't1', quantity: '300', unit: 'g', nutrients: cnut('69', '3'), source: 'tfda' })
      expect(set.components[1]).toEqual({ id: 'c2', name: '沙拉油', food_id: null, quantity: '10', unit: 'g', nutrients: cnut('88.4', '0'), source: 'estimate' })
      expect(w.emitted('saved')).toBeTruthy()
    })

    it('posted：份量 1 → 2，明細用量與營養一起加倍，送出 quantity 與加倍後的 components', async () => {
      apiMock.mockImplementation(async (_m: string, path: string) => (path === '/v1/events' ? { id: 'ev9' } : {}))
      const w = mount(MealForm, { props: { entry: dish(), mode: 'posted' } })
      await field(w, 'quantity').setValue('2')
      const first = w.findAll('[data-testid="component-row"]')[0]
      expect((first.find('input').element as HTMLInputElement).value).toBe('300')
      expect(w.find('[data-testid="components-total"]').find('[data-col="energy"]').text()).toBe('245.8')
      await w.find('form').trigger('submit')
      await flushPromises()
      const set = commitBody().payload.diet.amendments[0].set
      expect(set.quantity).toBe('2')
      expect(set.nutrients).toBeUndefined()
      expect(set.components.map((c: { quantity: string }) => c.quantity)).toEqual(['300', '20'])
      expect(set.components[1].nutrients.energy).toBe('176.8')
    })

    it('posted：份量改了又改回原值，明細回到原本的用量，不送 components', async () => {
      apiMock.mockImplementation(async (_m: string, path: string) => (path === '/v1/events' ? { id: 'ev9' } : {}))
      const w = mount(MealForm, { props: { entry: dish({ quantity: '3' }), mode: 'posted' } })
      await field(w, 'quantity').setValue('1')
      await field(w, 'quantity').setValue('3')
      await field(w, 'name').setValue('清炒高麗菜')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(commitBody().payload.diet.amendments[0].set).toEqual({ name: '清炒高麗菜' })
    })

    it('posted：明細用量無效時不送出', async () => {
      const w = mount(MealForm, { props: { entry: dish(), mode: 'posted' } })
      await w.findAll('[data-testid="component-row"]')[0].find('input').setValue('abc')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(apiMock).not.toHaveBeenCalled()
      expect(w.emitted('saved')).toBeFalsy()
    })

    it('份量清空後手動改明細，再填新份量：以清空前的份量為基準換算', async () => {
      apiMock.mockImplementation(async (_m: string, path: string) => (path === '/v1/events' ? { id: 'ev9' } : {}))
      const w = mount(MealForm, { props: { entry: dish(), mode: 'posted' } })
      await field(w, 'quantity').setValue('')
      await w.findAll('[data-testid="component-row"]')[0].find('input').setValue('300')
      await field(w, 'quantity').setValue('2')
      const inputs = w.findAll('[data-testid="component-row"] input')
      expect((inputs[0].element as HTMLInputElement).value).toBe('600')
      expect((inputs[1].element as HTMLInputElement).value).toBe('20')
    })

    it('送出中明細編輯停用', async () => {
      apiMock.mockImplementation(() => new Promise(() => {}))
      const w = mount(MealForm, { props: { entry: dish(), mode: 'posted' } })
      await w.findAll('[data-testid="component-row"]')[0].find('input').setValue('300')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(w.find('[data-testid="component-row"] input').attributes('disabled')).toBeDefined()
      expect(w.findAll('button').find((b) => b.text() === '存成組合')!.attributes('disabled')).toBeDefined()
    })

    it('draft：PUT 的紀錄帶 components、不帶 nutrients 與 source', async () => {
      apiMock.mockResolvedValue({})
      const event = draftEvent([dish(), entry({ id: 'b', name: '豆漿' })])
      const w = mount(MealForm, { props: { entry: event.payload!.diet!.entries![0], mode: 'draft', event, index: 0 } })
      await w.findAll('[data-testid="component-row"]')[0].find('input').setValue('300')
      await w.find('form').trigger('submit')
      await flushPromises()
      const [a, b] = apiMock.mock.calls[0][2].payload.diet.entries
      expect(a.components[0].quantity).toBe('300')
      expect('nutrients' in a).toBe(false)
      expect('source' in a).toBe(false)
      expect(a.food_id ?? null).toBeNull()
      expect(b.nutrients).toEqual(nut('650'))
    })
  })

  describe('amendment 模式', () => {
    const cur = () => entry({ food_id: null, source: 'user' })
    const mountAmend = (preview: Partial<DietEntry> = {}, extra: Record<string, unknown> = {}) =>
      mount(MealForm, { props: { mode: 'amendment', current: cur(), entry: { ...cur(), ...preview }, ...extra } })

    it('amendment 模式初始值為 entry（preview）', () => {
      const w = mountAmend({ name: '雞肉麵', quantity: '2' })
      expect((field(w, 'name').element as HTMLInputElement).value).toBe('雞肉麵')
      expect((field(w, 'quantity').element as HTMLInputElement).value).toBe('2')
    })

    it('amendment 模式改名稱後送出觸發 submit-set，set 只含 name', async () => {
      const w = mountAmend()
      await field(w, 'name').setValue('雞肉麵')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(w.emitted('submit-set')![0]).toEqual([{ name: '雞肉麵' }])
    })

    it('set 依 current 計算：preview 已改份量、使用者未動時，set 含 quantity', async () => {
      const w = mountAmend({ quantity: '2' })
      await field(w, 'name').setValue('雞肉麵')
      await w.find('form').trigger('submit')
      expect(w.emitted('submit-set')![0]).toEqual([{ name: '雞肉麵', quantity: '2' }])
    })

    it('沒有差異時顯示「與目前內容相同」不送出', async () => {
      const w = mountAmend()
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(w.text()).toContain('與目前內容相同')
      expect(w.emitted('submit-set')).toBeUndefined()
    })

    it('amendment 模式沒有作廢按鈕', () => {
      expect(mountAmend().find('[data-testid="void-open"]').exists()).toBe(false)
    })

    it('error.field 為 set.name 時顯示在名稱欄下', () => {
      const w = mountAmend({}, { error: { field: 'set.name', message: '品名過長' } })
      expect(w.text()).toContain('品名過長')
      expect(field(w, 'name').attributes('aria-invalid')).toBe('true')
    })

    it('amendment 模式不呼叫任何 API', async () => {
      const w = mountAmend()
      await field(w, 'name').setValue('雞肉麵')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(apiMock).not.toHaveBeenCalled()
      expect(w.emitted('saved')).toBeUndefined()
    })

    describe('沿用提案原本的 set', () => {
      const submit = async (w: ReturnType<typeof mount>) => {
        await w.find('form').trigger('submit')
        await flushPromises()
      }
      it('A：沒有食物、原本 set 有 nutrients，只改名稱時 nutrients 仍在 set', async () => {
        const w = mountAmend({ nutrients: nut('999') }, { originalSet: { nutrients: nut('999') } })
        await field(w, 'name').setValue('雞肉麵')
        await submit(w)
        expect(w.emitted('submit-set')![0]).toEqual([{ name: '雞肉麵', nutrients: nut('999') }])
      })

      it('B：目前引用食物、提案已改成自訂營養：不鎖定營養欄，set 含 food_id null 與 nutrients', async () => {
        const current = entry({ food_id: 'f1' })
        const preview = entry({ food_id: null, source: 'user', nutrients: nut('999') })
        const w = mount(MealForm, { props: { mode: 'amendment', current, entry: preview, originalSet: { nutrients: nut('999') } } })
        expect(w.text()).not.toContain('依食品資料庫計算')
        expect(field(w, 'nutrient_energy').attributes('disabled')).toBeUndefined()
        await field(w, 'name').setValue('雞肉麵')
        await submit(w)
        expect(w.emitted('submit-set')![0][0]).toEqual({ name: '雞肉麵', food_id: null, nutrients: nut('999') })
      })

      it('C：有明細的目標、原本 set 為 components: [] 加 nutrients：改營養後 set 含 components: []', async () => {
        const comp = { id: 'c1', name: '麵', food_id: null, quantity: '1', unit: '份', nutrients: nut('300'), source: 'user' }
        const current = entry({ food_id: null, components: [comp] })
        const preview = entry({ food_id: null, source: 'user', components: [], nutrients: nut('999') })
        const w = mount(MealForm, {
          props: { mode: 'amendment', current, entry: preview, originalSet: { components: [], nutrients: nut('999') } },
        })
        await field(w, 'nutrient_energy').setValue('888')
        await submit(w)
        expect(w.emitted('submit-set')![0][0]).toMatchObject({ components: [], nutrients: { ...nut('999'), energy: '888' } })
      })

      it('有明細的目標、原本 set 為 components: [] 加 nutrients：切到明細再切回，set 仍含 components: []', async () => {
        const comp = { id: 'c1', name: '麵', food_id: null, quantity: '1', unit: '份', nutrients: nut('300'), source: 'user' }
        const current = entry({ food_id: null, components: [comp] })
        const preview = entry({ food_id: null, source: 'user', components: [], nutrients: nut('999') })
        const w = mount(MealForm, {
          props: { mode: 'amendment', current, entry: preview, originalSet: { components: [], nutrients: nut('999') } },
        })
        await w.findAll('.mode button').find((b) => b.text() === '明細')!.trigger('click')
        await w.findAll('.mode button').find((b) => b.text() === '營養素')!.trigger('click')
        await submit(w)
        expect(w.emitted('submit-set')![0][0]).toMatchObject({ components: [], nutrients: nut('999') })
      })

      it('明細的錯誤（set.components[0].unit）顯示在明細區', () => {
        const comp = { id: 'c1', name: '麵', food_id: null, quantity: '1', unit: '份', nutrients: nut('300'), source: 'user' }
        const current = entry({ food_id: null, components: [comp] })
        const w = mount(MealForm, {
          props: { mode: 'amendment', current, entry: current, error: { field: 'set.components[0].unit', message: '單位不正確' } },
        })
        expect(w.find('.mode-panel').text()).toContain('單位不正確')
      })

      it('eaten_at 只差在秒：表單沒動時沿用原本 set 的 eaten_at', async () => {
        const w = mountAmend(
          { eaten_at: '2026-11-26T12:30:20+08:00' },
          { originalSet: { eaten_at: '2026-11-26T12:30:20+08:00' } },
        )
        await field(w, 'name').setValue('雞肉麵')
        await submit(w)
        expect(w.emitted('submit-set')![0][0]).toEqual({ name: '雞肉麵', eaten_at: '2026-11-26T12:30:20+08:00' })
      })
    })

    it('busy 時取消引用停用', () => {
      const w = mount(MealForm, { props: { mode: 'amendment', current: entry(), entry: entry(), busy: true } })
      expect(w.find('[data-testid="food-chip"] button').attributes('disabled')).toBeDefined()
    })
  })
})

describe('MealForm 新增模式', () => {
  const food = (over: Partial<Food> = {}): Food => ({
    id: 'food1', kind: 'food', owner: 'tfda', name: '白飯', aliases: '', category: '', description: '', brand: '',
    base_amount: '100', base_unit: 'g', nutrients: nut('130'), source: 'tfda', looked_up_at: null,
    status: 'active', units: [{ name: '碗', amount: '200' }], ingredients: [], ...over,
  })
  const mountNew = (manual = useManualCreate<MealSnapshot>()) => {
    const w = mount(MealForm, { props: { mode: 'new', manual }, global: { stubs: { FoodSearchList: true } } })
    return { w, manual }
  }
  // 在品名欄輸入 @關鍵字，從搜尋清單選取食品
  const pick = async (w: ReturnType<typeof mount>, f: Food, typed = `@${f.name.slice(0, 1)}`) => {
    await field(w, 'name').setValue(typed)
    w.findComponent(FoodSearchList).vm.$emit('pick', { id: f.id, ref: null, name: f.name, owner: f.owner, food: f })
    await flushPromises()
  }
  const unref = (w: ReturnType<typeof mount>) => w.find('[data-testid="food-chip"] button').trigger('click')
  const submit = async (w: ReturnType<typeof mount>) => {
    await w.find('form').trigger('submit')
    await flushPromises()
  }
  const body = () => apiMock.mock.calls.find((c) => c[1] === '/v1/events/manual')![2]

  beforeEach(() => {
    apiMock.mockReset()
  })

  it('@ 選食品帶入品名、基準用量與單位，營養唯讀並依份量預覽', async () => {
    const { w } = mountNew()
    await pick(w, food())
    expect((field(w, 'name').element as HTMLInputElement).value).toBe('白飯')
    expect(w.find('[data-testid="food-chip"]').text()).toContain('引用 白飯（衛福部）')
    expect((field(w, 'quantity').element as HTMLInputElement).value).toBe('100')
    expect((field(w, 'unit').element as HTMLSelectElement).value).toBe('g')
    expect(field(w, 'unit').findAll('option').map((o) => o.text())).toEqual(['g', '碗'])
    await field(w, 'unit').setValue('碗')
    await field(w, 'quantity').setValue('1')
    expect((field(w, 'nutrient_energy').element as HTMLInputElement).value).toBe('260')
    expect(field(w, 'nutrient_energy').attributes('disabled')).toBeDefined()
  })

  it('切到明細後沒有任何項目：顯示「至少要有一項明細」，不送出', async () => {
    const { w } = mountNew()
    await field(w, 'name').setValue('便當')
    await w.findAll('.mode button').find((b) => b.text() === '明細')!.trigger('click')
    await submit(w)
    expect(w.text()).toContain('至少要有一項明細')
    expect(apiMock).not.toHaveBeenCalled()
  })

  it('已填營養切到明細後儲存：送出明細，不送營養', async () => {
    apiMock.mockResolvedValue({ id: 'ev1' })
    const { w } = mountNew()
    await field(w, 'name').setValue('便當')
    await field(w, 'quantity').setValue('1')
    await field(w, 'unit').setValue('個')
    await field(w, 'nutrient_energy').setValue('850')
    await w.findAll('.mode button').find((b) => b.text() === '明細')!.trigger('click')
    expect(w.findAll('[data-testid="component-row"]')).toHaveLength(1)
    await submit(w)
    const e = body().payload.diet.entries[0]
    expect(e.nutrients).toBeUndefined()
    expect(e.components).toHaveLength(1)
    expect(e.components[0]).toMatchObject({ name: '便當', food_id: null, quantity: '1', unit: '個', source: 'user' })
    expect(e.components[0].nutrients.energy).toBe('850')
  })

  it('選取後品名改為食品名稱（@關鍵字移除），之後仍可修改', async () => {
    const { w } = mountNew()
    await pick(w, food(), '午餐@白')
    expect((field(w, 'name').element as HTMLInputElement).value).toBe('白飯')
    await field(w, 'name').setValue('午餐白飯')
    expect((field(w, 'name').element as HTMLInputElement).value).toBe('午餐白飯')
    expect(w.find('[data-testid="food-chip"]').text()).toContain('引用 白飯（衛福部）')
  })

  it('取消引用後營養可編輯且初始為預覽值，送出帶 nutrients 與 source user', async () => {
    apiMock.mockResolvedValue({ created: true, event: {} })
    const { w } = mountNew()
    await pick(w, food())
    await field(w, 'quantity').setValue('200')
    await unref(w)
    expect(field(w, 'nutrient_energy').attributes('disabled')).toBeUndefined()
    expect((field(w, 'nutrient_energy').element as HTMLInputElement).value).toBe('260')
    await field(w, 'nutrient_energy').setValue('300')
    await submit(w)
    const e = body().payload.diet.entries[0]
    expect(e.food_id).toBeNull()
    expect(e.source).toBe('user')
    expect(e.nutrients.energy).toBe('300')
    expect(e.quantity).toBe('200')
    expect(e.unit).toBe('g')
  })

  it('有食品時送出不帶 nutrients', async () => {
    apiMock.mockResolvedValue({ created: true, event: {} })
    const { w } = mountNew()
    await field(w, 'eaten_at').setValue('2026-11-30T12:30')
    await field(w, 'meal_tag').setValue('lunch')
    await pick(w, food())
    await field(w, 'note').setValue('少飯')
    await submit(w)
    const b = body()
    expect(b.kind).toBe('meal')
    expect(b.occurred_on).toBe('2026-11-30')
    expect(b.payload.diet.entries).toEqual([
      {
        eaten_at: '2026-11-30T12:30:00+08:00', meal_tag: 'lunch', name: '白飯', food_id: 'food1',
        quantity: '100', unit: 'g', note: '少飯',
      },
    ])
    expect(w.emitted('saved')).toBeTruthy()
  })

  it('有食品時數量、單位必填', async () => {
    const { w } = mountNew()
    await pick(w, food())
    await field(w, 'quantity').setValue('')
    await submit(w)
    expect(w.text()).toContain('請輸入數量')
    expect(apiMock).not.toHaveBeenCalled()
  })

  it('後端錯誤 entries[0].components[0].unit 顯示在明細區，不在單位欄', async () => {
    apiMock.mockRejectedValue(new ApiError(400, 'invalid', '這個食物沒有這個單位', 'entries[0].components[0].unit'))
    const { w } = mountNew()
    await field(w, 'name').setValue('便當')
    await field(w, 'nutrient_energy').setValue('850')
    await w.findAll('.mode button').find((b) => b.text() === '明細')!.trigger('click')
    await submit(w)
    expect(w.find('.mode-panel').text()).toContain('這個食物沒有這個單位')
    expect(field(w, 'unit').element.closest('.ff')!.textContent).not.toContain('這個食物沒有這個單位')
  })

  it('後端錯誤 entries[0].unit 顯示在單位欄', async () => {
    apiMock.mockRejectedValue(new ApiError(400, 'invalid', '食品沒有這個單位', 'entries[0].unit'))
    const { w } = mountNew()
    await pick(w, food())
    await submit(w)
    expect(field(w, 'unit').element.closest('.ff')!.textContent).toContain('食品沒有這個單位')
  })

  it('回應遺失後重開恢復上次內容', async () => {
    apiMock.mockRejectedValueOnce(new TypeError('network'))
    const manual = useManualCreate<MealSnapshot>()
    const { w } = mountNew(manual)
    await pick(w, food())
    await field(w, 'name').setValue('我的白飯')
    await submit(w)
    expect(w.emitted('saved')).toBeFalsy()
    w.unmount()
    const { w: w2 } = mountNew(manual)
    expect((field(w2, 'name').element as HTMLInputElement).value).toBe('我的白飯')
    expect(w2.text()).toContain('白飯（衛福部）')
    expect(field(w2, 'nutrient_energy').attributes('disabled')).toBeDefined()
    expect(field(w2, 'unit').element.tagName).toBe('SELECT')
  })

  it('stale 時提示並 emit saved', async () => {
    const manual = useManualCreate<MealSnapshot>()
    // 先讓一筆內容的送出結果不明，再改內容重送，伺服器回報已存在
    apiMock.mockRejectedValueOnce(new TypeError('network')).mockResolvedValueOnce({ created: false, event: {} })
    const { w } = mountNew(manual)
    await pick(w, food())
    await submit(w)
    await field(w, 'name').setValue('不同的內容')
    await submit(w)
    expect(w.emitted('saved')).toBeTruthy()
    const { notice } = await import('../lib/notice')
    expect(notice.value).toContain(STALE_MESSAGE)
  })

  it('取消引用後單位為文字欄、晶片消失；再以 @ 引用恢復唯讀營養', async () => {
    const { w } = mountNew()
    await pick(w, food())
    await field(w, 'unit').setValue('碗')
    await unref(w)
    expect(w.find('[data-testid="food-chip"]').exists()).toBe(false)
    expect(field(w, 'unit').element.tagName).toBe('INPUT')
    expect((field(w, 'unit').element as HTMLInputElement).value).toBe('碗')
    expect((field(w, 'name').element as HTMLInputElement).value).toBe('白飯')
    await pick(w, food({ id: 'food2', name: '糙米飯', nutrients: nut('150'), units: [] }))
    expect((field(w, 'name').element as HTMLInputElement).value).toBe('糙米飯')
    expect(field(w, 'unit').element.tagName).toBe('SELECT')
    expect(field(w, 'nutrient_energy').attributes('disabled')).toBeDefined()
    expect((field(w, 'nutrient_energy').element as HTMLInputElement).value).toBe('150')
  })

  it('取消引用的狀態送出結果不明後重開，仍為自訂且營養可編輯', async () => {
    apiMock.mockRejectedValueOnce(new TypeError('network'))
    const manual = useManualCreate<MealSnapshot>()
    const { w } = mountNew(manual)
    await pick(w, food())
    await unref(w)
    await submit(w)
    w.unmount()
    const { w: w2 } = mountNew(manual)
    expect(w2.find('[data-testid="food-chip"]').exists()).toBe(false)
    expect(field(w2, 'nutrient_energy').attributes('disabled')).toBeUndefined()
    expect((field(w2, 'nutrient_energy').element as HTMLInputElement).value).toBe('130')
  })

  it('沒有「選食品」區塊與「改成自訂營養」，取消引用只在晶片上', async () => {
    const { w } = mountNew()
    expect(w.find('.ff-food').exists()).toBe(false)
    await pick(w, food())
    expect(w.findAll('button').filter((b) => /自訂/.test(b.text()))).toHaveLength(0)
    expect(w.find('[data-testid="food-chip"] button').attributes('aria-label')).toBe('取消引用')
  })

  it('後端錯誤 entries[0].food_id 顯示在品名欄', async () => {
    apiMock.mockRejectedValue(new ApiError(400, 'invalid', '找不到這個食品', 'entries[0].food_id'))
    const { w } = mountNew()
    await pick(w, food())
    await submit(w)
    expect(field(w, 'name').element.closest('.ff')!.textContent).toContain('找不到這個食品')
  })

  it('沒選食品送出：數量、單位為 null，營養預設 0，source user', async () => {
    apiMock.mockResolvedValue({ created: true, event: {} })
    const { w } = mountNew()
    await field(w, 'name').setValue('朋友的蛋糕')
    await submit(w)
    const e = body().payload.diet.entries[0]
    expect(e).toMatchObject({ name: '朋友的蛋糕', food_id: null, quantity: null, unit: null, source: 'user', meal_tag: null })
    expect(Object.values(e.nutrients)).toEqual(Array(9).fill('0'))
  })

  it('時間預設現在（台北時間）', () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-11-30T04:30:00Z'))
    try {
      const { w } = mountNew()
      expect((field(w, 'eaten_at').element as HTMLInputElement).value).toBe('2026-11-30T12:30')
    } finally {
      vi.useRealTimers()
    }
  })

  it('儲存中儲存與取消停用', async () => {
    let done: (v: unknown) => void = () => {}
    apiMock.mockReturnValue(new Promise((r) => (done = r)))
    const { w } = mountNew()
    await field(w, 'name').setValue('蛋糕')
    await w.find('form').trigger('submit')
    const btn = (t: string) => w.findAll('button').find((b) => b.text() === t)!
    expect(btn('儲存').attributes('disabled')).toBeDefined()
    expect(btn('取消').attributes('disabled')).toBeDefined()
    done({ created: true, event: {} })
    await flushPromises()
  })

  it('非表單錯誤（500、ID 已被使用）走 showError，不顯示在表單', async () => {
    const { notice } = await import('../lib/notice')
    for (const err of [new ApiError(500, 'internal', '伺服器錯誤'), new ApiError(409, 'conflict', '這個 ID 已被使用')]) {
      notice.value = null
      apiMock.mockReset()
      apiMock.mockRejectedValueOnce(err)
      const { w } = mountNew()
      await field(w, 'name').setValue('蛋糕')
      await submit(w)
      expect(notice.value).toBeTruthy()
      expect(w.find('[role=alert]').exists()).toBe(false)
      expect(w.emitted('saved')).toBeFalsy()
    }
  })

  it('儲存中面板關閉（表單卸載）後被拒絕：以通知顯示錯誤', async () => {
    const { notice } = await import('../lib/notice')
    notice.value = null
    let reject!: (e: unknown) => void
    apiMock.mockReturnValue(new Promise((_, r) => (reject = r)))
    const { w } = mountNew()
    await field(w, 'name').setValue('蛋糕')
    await submit(w)
    w.unmount()
    reject(new ApiError(400, 'invalid', '品名不正確', 'entries[0].name'))
    await flushPromises()
    expect(notice.value).toContain('品名不正確')
  })

  it('conflict（非 ID 已被使用）顯示在表單底部', async () => {
    apiMock.mockRejectedValueOnce(new ApiError(409, 'conflict', '資料已變更'))
    const { w } = mountNew()
    await field(w, 'name').setValue('蛋糕')
    await submit(w)
    expect(w.find('.err').text()).toContain('資料已變更')
  })

  it('新增模式不顯示作廢', () => {
    const { w } = mountNew()
    expect(w.find('[data-testid="void-open"]').exists()).toBe(false)
  })
})
