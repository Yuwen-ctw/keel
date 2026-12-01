import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import DietOverview from './DietOverview.vue'
import { ApiError } from '../../lib/api'

const zero = { energy: '0', protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0' }
const grp = (key: string) => ({ key, from: key, to: key, days: 1, recorded_days: 1, values: { ...zero, energy: '1500' }, breaches: {} })
const meal = (o: Record<string, unknown>) => ({
  id: 'm1', event_id: 'e1', event_status: 'confirmed', eaten_at: '2026-11-27T04:00:00Z', eaten_on: '2026-11-27',
  meal_tag: 'lunch', name: '雞胸便當', food_id: null, quantity: null, unit: null, nutrients: zero, source: 'user', note: null, ...o,
})

function setup(targets: unknown[], meals: unknown[] = [], drafts = { count: 0, energy: '0' }) {
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/v1/nutrition/summary'))
      return { period: 'day', from: '', to: '', groups: [grp('2026-11-27')], targets }
    if (path.startsWith('/v1/diet/meals')) return { entries: meals }
    if (path.startsWith('/v1/diet/drafts/summary')) return drafts
    throw new Error('unexpected ' + path)
  })
}

beforeEach(() => { apiMock.mockReset() })

describe('DietOverview', () => {
  it('沒有門檻時渲染熱量與蛋白質兩個趨勢', async () => {
    setup([])
    const w = mount(DietOverview)
    await flushPromises()
    const t = w.findAllComponents({ name: 'NutrientTrend' })
    expect(t.map((x) => x.props('nutrient'))).toEqual(['energy', 'protein'])
  })

  it('只有蛋白質門檻時只渲染蛋白質', async () => {
    setup([{ nutrient: 'protein', min: '80', max: null }])
    const w = mount(DietOverview)
    await flushPromises()
    expect(w.findAllComponents({ name: 'NutrientTrend' }).map((x) => x.props('nutrient'))).toEqual(['protein'])
    expect(w.text()).toContain('記錄 1 / 1 天')
  })

  it('今日的數值只顯示數值與單位，超標標示紅色', async () => {
    setup([{ nutrient: 'energy', min: null, max: '1200' }])
    const w = mount(DietOverview)
    await flushPromises()
    const el = w.find('[data-testid="today-energy"]')
    expect(el.text()).toContain('1,500 kcal')
    expect(el.text()).not.toContain('上限')
    expect(el.classes()).toContain('alert')
  })

  it('草稿列顯示待確認標記而非未入帳文字，並顯示未入帳摘要', async () => {
    setup([], [meal({}), meal({ id: 'm2', event_id: 'e2', event_status: 'draft', name: '拿鐵' })], { count: 2, energy: '350' })
    const w = mount(DietOverview)
    await flushPromises()
    const rows = w.findAll('[data-testid="meal-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[1].find('[data-testid="badge-draft"]').exists()).toBe(true)
    expect(rows[1].text()).not.toContain('未入帳')
    expect(rows[0].find('[data-testid="badge-draft"]').exists()).toBe(false)
    expect(w.text()).toContain('另有 2 筆、共 350 kcal 未入帳')
  })

  it('今日飲食紀錄預設全部展開，當日合計不含草稿', async () => {
    setup([], [meal({ nutrients: { ...zero, energy: '500' } }), meal({ id: 'm2', event_id: 'e2', event_status: 'draft', name: '拿鐵', nutrients: { ...zero, energy: '350' } })], { count: 1, energy: '350' })
    const w = mount(DietOverview)
    await flushPromises()
    const rows = w.findAll('[data-testid="meal-row"]')
    expect(rows).toHaveLength(2)
    expect(w.get('[role="region"]').attributes('aria-label')).toBe('今日飲食紀錄')
    expect(rows[1].attributes('data-draft')).toBeDefined()
    expect(w.find('[data-testid="day-total"] td[data-col="energy"]').text()).toBe('500')
  })

  const stubs = {
    DraftCard: { name: 'DraftCard', props: ['eventId'], emits: ['changed'], template: '<div data-testid="dc" />' },
    MealForm: { name: 'MealForm', props: ['entry', 'mode'], emits: ['saved', 'cancel'], template: '<div data-testid="mf" />' },
  }
  const mountStub = () => mount(DietOverview, { global: { stubs }, attachTo: document.body })
  const rowsSetup = () =>
    setup([], [meal({}), meal({ id: 'm2', event_id: 'e2', event_status: 'draft', name: '拿鐵' })], { count: 1, energy: '100' })

  it('點草稿列開啟 DraftCard；仍是草稿的修改只重載，不關閉；確認後關閉', async () => {
    rowsSetup()
    const w = mountStub()
    await flushPromises()
    await w.findAll('[data-testid="meal-row"]')[1].trigger('click')
    const dc = w.findComponent({ name: 'DraftCard' })
    expect(dc.exists()).toBe(true)
    expect(dc.props('eventId')).toBe('e2')
    const before = apiMock.mock.calls.length
    dc.vm.$emit('changed', { id: 'e2', status: 'draft' })
    await flushPromises()
    expect(apiMock.mock.calls.length).toBeGreaterThan(before)
    expect(w.findComponent({ name: 'DraftCard' }).exists()).toBe(true)
    w.findComponent({ name: 'DraftCard' }).vm.$emit('changed', { id: 'e2', status: 'confirmed' })
    await flushPromises()
    expect(w.findComponent({ name: 'DraftCard' }).exists()).toBe(false)
    w.unmount()
  })

  it('點已入帳列開啟 MealForm（posted）；saved 後重載並關閉', async () => {
    rowsSetup()
    const w = mountStub()
    await flushPromises()
    await w.findAll('[data-testid="meal-row"]')[0].trigger('click')
    const mf = w.findComponent({ name: 'MealForm' })
    expect(mf.props('mode')).toBe('posted')
    expect(mf.props('entry').id).toBe('m1')
    const before = apiMock.mock.calls.filter((c) => String(c[1]).startsWith('/v1/diet/meals')).length
    mf.vm.$emit('saved')
    await flushPromises()
    expect(apiMock.mock.calls.filter((c) => String(c[1]).startsWith('/v1/diet/meals')).length).toBe(before + 1)
    expect(w.findComponent({ name: 'MealForm' }).exists()).toBe(false)
    w.unmount()
  })

  it('載入失敗顯示錯誤與重試', async () => {
    apiMock.mockRejectedValue(new ApiError(500, 'internal', 'x'))
    const w = mountStub()
    await flushPromises()
    expect(w.findAll('[role="alert"]').length).toBe(2)
    w.unmount()
  })

  it('首次載入顯示載入中；切換區間時以載入中取代舊圖表', async () => {
    let release: (v: unknown) => void = () => {}
    apiMock.mockImplementation((_m: string, path: string) => {
      if (path.startsWith('/v1/nutrition/summary')) return new Promise((r) => { release = r })
      return new Promise(() => {})
    })
    const w = mountStub()
    expect(w.text()).toContain('載入中')
    release({ period: 'day', from: '', to: '', groups: [grp('2026-11-27')], targets: [] })
    await flushPromises()
    setup([])
    await flushPromises()
    expect(w.findAllComponents({ name: 'NutrientTrend' }).length).toBeGreaterThan(0)
    apiMock.mockImplementation(() => new Promise(() => {}))
    await w.findAll('.chip').find((b) => b.text() === '一個月')!.trigger('click')
    expect(w.find('[data-testid="trend-loading"]').exists()).toBe(true)
    expect(w.findAllComponents({ name: 'NutrientTrend' })).toHaveLength(0)
    w.unmount()
  })

  it('區間預設一週，只有五個中文選項', async () => {
    setup([])
    const w = mountStub()
    await flushPromises()
    const chips = w.findAll('.ranges .chip')
    expect(chips.map((c) => c.text())).toEqual(['一週', '一個月', '三個月', '半年', '一年'])
    expect(chips[0].attributes('aria-pressed')).toBe('true')
    w.unmount()
  })
})
