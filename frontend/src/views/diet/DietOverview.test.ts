import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import DietOverview from './DietOverview.vue'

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

  it('今天的數值顯示門檻並標示超標', async () => {
    setup([{ nutrient: 'energy', min: null, max: '1200' }])
    const w = mount(DietOverview)
    await flushPromises()
    const el = w.find('[data-testid="today-energy"]')
    expect(el.text()).toContain('1,500 / 上限 1,200 kcal')
    expect(el.classes()).toContain('alert')
  })

  it('草稿列顯示未入帳，並顯示未入帳摘要', async () => {
    setup([], [meal({}), meal({ id: 'm2', event_id: 'e2', event_status: 'draft', name: '拿鐵' })], { count: 2, energy: '350' })
    const w = mount(DietOverview)
    await flushPromises()
    const rows = w.findAll('[data-testid="meal-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[1].text()).toContain('未入帳')
    expect(rows[0].text()).not.toContain('未入帳')
    expect(w.text()).toContain('另有 2 筆、共 350 kcal 未入帳')
  })
})
