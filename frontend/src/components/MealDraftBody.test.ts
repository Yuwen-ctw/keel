import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import MealDraftBody from './MealDraftBody.vue'
import type { EventDoc } from '../lib/events'

const nut = (energy: string, protein = '10') => ({
  energy, protein, fat: '5', saturated_fat: '1', trans_fat: '0', carbohydrate: '40', sugar: '3', sodium: '200', fiber: '2',
})

const mealEvent = (): EventDoc => ({
  id: 'e1',
  kind: 'meal',
  status: 'draft',
  occurred_on: '2026-11-26',
  note: '',
  payload: {
    diet: {
      entries: [
        { id: 'a', eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name: '牛肉麵', food_id: null, food_ref: 'ref:noodle', quantity: '1.5', unit: '碗', nutrients: nut('650'), source: 'estimate', note: '' },
        { id: 'b', eaten_at: '2026-11-26T08:05:00+08:00', meal_tag: 'breakfast', name: '豆漿', food_id: 'f1', quantity: '1', unit: '杯', nutrients: nut('120', '8'), source: 'food', note: '' },
      ],
      new_foods: [
        { ref: 'noodle', save: true, food: { name: '牛肉麵', brand: '老張' } },
        { ref: 'milk', save: true, food: { name: '豆漿', brand: '' } },
      ],
    },
  },
})

describe('MealDraftBody', () => {
  it('每筆紀錄一列，估算的列有「估算」標示', () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    const rows = w.findAll('[data-testid="meal-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('12:30')
    expect(rows[0].text()).toContain('午餐')
    expect(rows[0].text()).toContain('牛肉麵')
    expect(rows[0].text()).toContain('1.5 碗')
    expect(rows[0].text()).toContain('650')
    expect(rows[0].text()).toContain('估算')
    expect(rows[1].text()).not.toContain('估算')
  })

  it('點列展開九項營養素', async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    expect(w.text()).not.toContain('膳食纖維')
    await w.find('[data-testid="meal-row"] button').trigger('click')
    expect(w.text()).toContain('膳食纖維')
    expect(w.text()).toContain('飽和脂肪')
  })

  it('取消勾選第一個新食物，emit 的 payload new_foods[0].save 為 false', async () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: true } })
    expect(w.text()).toContain('加入食物庫')
    expect(w.text()).toContain('老張')
    await w.findAll('input[type="checkbox"]')[0].setValue(false)
    const payload = w.emitted('update')![0][0] as { diet: { new_foods: { save: boolean }[]; entries: unknown[] } }
    expect(payload.diet.new_foods[0].save).toBe(false)
    expect(payload.diet.new_foods[1].save).toBe(true)
    expect(payload.diet.entries).toHaveLength(2)
  })

  it('不可編輯時勾選框 disabled', () => {
    const w = mount(MealDraftBody, { props: { event: mealEvent(), editable: false } })
    expect(w.find('input[type="checkbox"]').attributes('disabled')).toBeDefined()
  })

  it('修改提案草稿：顯示 current → preview', () => {
    const ev: EventDoc = {
      id: 'e2', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-26', note: '',
      payload: {
        diet: {
          amendments: [
            { target_id: 'a', set: { quantity: '2' }, current: { name: '牛肉麵', nutrients: nut('650') }, preview: { name: '牛肉麵', nutrients: nut('1300') } },
            { target_id: 'b', void: true, set: {}, current: { name: '豆漿', nutrients: nut('120') }, preview: { name: '豆漿', nutrients: nut('120') } },
          ],
        },
      },
    }
    const w = mount(MealDraftBody, { props: { event: ev, editable: false } })
    expect(w.text()).toContain('650 → 1,300')
    expect(w.text()).toContain('作廢')
  })

  it('已確認的修改提案：顯示 before → preview', () => {
    const ev: EventDoc = {
      id: 'e2', kind: 'meal_amendment', status: 'confirmed', occurred_on: '2026-11-26', note: '',
      payload: {
        diet: { amendments: [{ target_id: 'a', set: { quantity: '2' }, before: { name: '牛肉麵', nutrients: nut('650') }, preview: { name: '牛肉麵', nutrients: nut('1300') } }] },
      },
    }
    const w = mount(MealDraftBody, { props: { event: ev, editable: false } })
    expect(w.text()).toContain('650 → 1,300')
  })
})
