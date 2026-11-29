import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import NutrientTrend from './NutrientTrend.vue'
import type { SummaryGroup, Target } from '../lib/diet'

const zero = { energy: '0', protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0' }
function group(i: number, energy: string, over = 0, under = 0, days = 1): SummaryGroup {
  const d = `2026-11-${String(i + 1).padStart(2, '0')}`
  return { key: d, from: d, to: d, days, recorded_days: days, values: { ...zero, energy }, breaches: { energy: { over, under } } }
}
const maxT: Target = { nutrient: 'energy', min: null, max: '1800' }

describe('NutrientTrend', () => {
  it('day：超標的長條為提醒色，並顯示超標天數', () => {
    const groups = Array.from({ length: 14 }, (_, i) => (i === 3 ? group(i, '1900', 1) : group(i, '1500')))
    const w = mount(NutrientTrend, { props: { groups, nutrient: 'energy', target: maxT, period: 'day' } })
    expect(w.text()).toContain('熱量 ≤1,800')
    expect(w.get('[data-testid="trend-summary"]').text()).toBe('▲1 / 14 天')
    const bars = w.findAll('[data-testid="bar"]')
    expect(bars).toHaveLength(14)
    expect(bars[3].classes()).toContain('alert')
    expect(bars[0].classes()).not.toContain('alert')
  })

  it('month：超標比例超過一半為最深一級', () => {
    const g: SummaryGroup = { ...group(0, '1700', 18, 0, 30), key: '2026-11', from: '2026-11-01', to: '2026-11-30' }
    const w = mount(NutrientTrend, { props: { groups: [g], nutrient: 'energy', target: maxT, period: 'month' } })
    expect(w.find('[data-testid="bar"]').classes()).toContain('lvl-3')
  })

  it('week：沒有超標為一般色', () => {
    const g = group(0, '1500', 0, 0, 7)
    const w = mount(NutrientTrend, { props: { groups: [g], nutrient: 'energy', target: maxT, period: 'week' } })
    expect(w.find('[data-testid="bar"]').classes()).toContain('lvl-0')
  })

  it('只有下限時文字為未達；點選長條顯示期間與數值', async () => {
    const t: Target = { nutrient: 'energy', min: '1200', max: null }
    const w = mount(NutrientTrend, { props: { groups: [group(0, '1000', 0, 1)], nutrient: 'energy', target: t, period: 'day' } })
    expect(w.text()).toContain('熱量 ≥1,200')
    expect(w.get('[data-testid="trend-summary"]').text()).toBe('▼1 / 1 天')
    await w.find('[data-testid="bar"]').trigger('click')
    expect(w.find('[data-testid="picked"]').text()).toContain('1,000')
  })

  it('兩者都有時文字合併', () => {
    const t: Target = { nutrient: 'energy', min: '1200', max: '1800' }
    const w = mount(NutrientTrend, { props: { groups: [group(0, '1900', 1, 0), group(1, '1000', 0, 1)], nutrient: 'energy', target: t, period: 'day' } })
    expect(w.text()).toContain('熱量 1,200–1,800')
    expect(w.get('[data-testid="trend-summary"]').text()).toBe('▲1 ▼1 / 2 天')
    expect(w.get('[data-testid="trend-summary"]').attributes('aria-label')).toBe('超標 1 天、未達 1 天，共 2 天')
  })

  it('沒有 breaches 時 day 以數值與門檻比較', () => {
    const g = (i: number, e: string): SummaryGroup => ({ ...group(i, e), breaches: {} })
    const w = mount(NutrientTrend, { props: { groups: [g(0, '1900'), g(1, '1500')], nutrient: 'energy', target: maxT, period: 'day' } })
    const bars = w.findAll('[data-testid="bar"]')
    expect(bars[0].classes()).toContain('alert')
    expect(bars[1].classes()).not.toContain('alert')
    expect(w.get('[data-testid="trend-summary"]').text()).toBe('▲1 / 2 天')
  })

  it('week 分級邊界：25% 為第一級、50% 為第二級、超過 50% 為第三級', () => {
    const cls = (over: number) =>
      mount(NutrientTrend, { props: { groups: [group(0, '1700', over, 0, 8)], nutrient: 'energy', target: maxT, period: 'week' } })
        .find('[data-testid="bar"]').classes()
    expect(cls(2)).toContain('lvl-1')
    expect(cls(4)).toContain('lvl-2')
    expect(cls(5)).toContain('lvl-3')
  })

  it('沒有門檻時只顯示名稱、不顯示摘要', () => {
    const w = mount(NutrientTrend, { props: { groups: [group(0, '1500')], nutrient: 'energy', period: 'day' } })
    expect(w.find('.ttl').text()).toBe('熱量')
    expect(w.find('[data-testid="trend-summary"]').exists()).toBe(false)
  })

  it('數值為 0 的長條仍可點選', async () => {
    const w = mount(NutrientTrend, { props: { groups: [group(0, '0')], nutrient: 'energy', target: maxT, period: 'day' } })
    await w.find('[data-testid="bar"]').trigger('click')
    expect(w.find('[data-testid="picked"]').exists()).toBe(true)
  })
})
