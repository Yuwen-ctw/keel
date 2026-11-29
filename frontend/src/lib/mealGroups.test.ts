import { describe, expect, it } from 'vitest'
import { groupMeals } from './mealGroups'
import type { MealEntry, Nutrients } from './diet'

const nut = (energy: string): Nutrients => ({
  energy, protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
})
const entry = (id: string, tag: string | null, at: string, energy = '0', status = 'confirmed'): MealEntry => ({
  id, event_id: `e${id}`, event_status: status, eaten_at: at, eaten_on: at.slice(0, 10), meal_tag: tag, name: id,
  food_id: null, quantity: null, unit: null, nutrients: nut(energy), source: 'user', note: null, components: [],
})

describe('groupMeals', () => {
  it('依早餐、午餐、晚餐、點心、未指定排序，只列有紀錄者', () => {
    const { groups } = groupMeals([
      entry('a', 'snack', '2026-11-29T15:00:00Z'),
      entry('b', null, '2026-11-29T20:00:00Z'),
      entry('c', 'breakfast', '2026-11-29T07:00:00Z'),
    ])
    expect(groups.map((g) => g.key)).toEqual(['breakfast', 'snack', 'none'])
  })

  it('組內依 eaten_at 排序', () => {
    const { groups } = groupMeals([
      entry('late', 'lunch', '2026-11-29T13:00:00Z'),
      entry('early', 'lunch', '2026-11-29T11:00:00Z'),
    ])
    expect(groups[0].entries.map((e) => e.id)).toEqual(['early', 'late'])
  })

  it('不認得的 meal_tag 歸入未指定', () => {
    const { groups } = groupMeals([entry('a', 'brunch', '2026-11-29T10:00:00Z')])
    expect(groups[0].key).toBe('none')
    expect(groups[0].label).toBe('未指定')
  })

  it('餐別與當日合計為十進位精確加總', () => {
    const { groups, total } = groupMeals([
      entry('a', 'lunch', '2026-11-29T11:00:00Z', '0.1'),
      entry('b', 'lunch', '2026-11-29T12:00:00Z', '0.2'),
    ])
    expect(groups[0].total.energy).toBe('0.3')
    expect(total.energy).toBe('0.3')
  })

  it('合計不含草稿；只有草稿的餐別仍列出、合計為 0', () => {
    const { groups, total } = groupMeals([
      entry('a', 'lunch', '2026-11-29T11:00:00Z', '500', 'draft'),
      entry('b', 'dinner', '2026-11-29T18:00:00Z', '300'),
    ])
    expect(groups.map((g) => g.key)).toEqual(['lunch', 'dinner'])
    expect(groups[0].total.energy).toBe('0')
    expect(total.energy).toBe('300')
  })
})
