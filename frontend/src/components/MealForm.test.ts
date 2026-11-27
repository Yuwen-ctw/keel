import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import MealForm from './MealForm.vue'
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

describe('MealForm', () => {
  beforeEach(() => apiMock.mockReset())

  it('有 food_id：營養素 disabled，按「改成自訂營養」後可編輯，set 含 nutrients', async () => {
    apiMock.mockResolvedValue({ id: 'new' })
    const w = mount(MealForm, { props: { entry: entry(), mode: 'posted' } })
    expect(w.text()).toContain('依食物庫計算')
    expect(field(w, 'nutrient_energy').attributes('disabled')).toBeDefined()
    await w.findAll('button').find((b) => b.text() === '改成自訂營養')!.trigger('click')
    const e = field(w, 'nutrient_energy')
    expect(e.attributes('disabled')).toBeUndefined()
    await e.setValue('700')
    await w.find('form').trigger('submit')
    await flushPromises()
    const post = apiMock.mock.calls.find((c) => c[0] === 'POST' && c[1] === '/v1/events')!
    const set = post[2].payload.diet.amendments[0].set
    expect(set.nutrients.energy).toBe('700')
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
    await w.findAll('button').find((b) => b.text() === '改成自訂營養')!.trigger('click')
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
})
