import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import MealDayTable from './MealDayTable.vue'
import type { MealEntry, Nutrients } from '../lib/diet'
import type { MealGroupKey } from '../lib/mealGroups'

const nut = (energy: string): Nutrients => ({
  energy, protein: '1', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
})
const entry = (id: string, tag: string | null, at: string, energy: string, status = 'confirmed'): MealEntry => ({
  id, event_id: `e${id}`, event_status: status, eaten_at: at, eaten_on: '2026-11-29', meal_tag: tag, name: `品項${id}`,
  food_id: null, quantity: null, unit: null, nutrients: nut(energy), source: 'user', note: null, components: [],
})
const entries = () => [
  entry('a', 'breakfast', '2026-11-29T07:00:00Z', '300'),
  entry('b', 'lunch', '2026-11-29T12:00:00Z', '500'),
  entry('c', 'lunch', '2026-11-29T13:00:00Z', '200', 'draft'),
]
const mountTable = (open: MealGroupKey[] = [], list = entries()) =>
  mount(MealDayTable, { props: { entries: list, open }, attachTo: document.body })

describe('MealDayTable', () => {
  it('open 為空時只顯示餐別列與當日合計', () => {
    const w = mountTable()
    expect(w.findAll('[data-testid="meal-group"]')).toHaveLength(2)
    expect(w.findAll('[data-testid="meal-row"]')).toHaveLength(0)
    expect(w.find('[data-testid="day-total"] [data-col="energy"]').text()).toBe('800')
    w.unmount()
  })

  it('點餐別列 emit update:open 加入／移除該餐別', async () => {
    const w = mountTable(['lunch'])
    const groups = w.findAll('[data-testid="meal-group"]')
    expect(groups[1].attributes('aria-expanded')).toBe('true')
    await groups[0].trigger('click')
    expect(w.emitted('update:open')!.at(-1)![0]).toEqual(['lunch', 'breakfast'])
    await w.setProps({ open: ['lunch', 'breakfast'] })
    await groups[1].trigger('click')
    expect(w.emitted('update:open')!.at(-1)![0]).toEqual(['breakfast'])
    w.unmount()
  })

  it('open 含該餐別時列出每筆，點列 emit select', async () => {
    const w = mountTable(['lunch'])
    const rows = w.findAll('[data-testid="meal-row"]')
    expect(rows).toHaveLength(2)
    await rows[0].trigger('click')
    expect((w.emitted('select')![0][0] as MealEntry).id).toBe('b')
    w.unmount()
  })

  it('名稱被截斷時點名稱只顯示全名、不 emit select', async () => {
    const w = mountTable(['breakfast'])
    const tn = w.find('[data-testid="meal-row"] .tn')
    Object.defineProperty(tn.element, 'scrollWidth', { configurable: true, value: 200 })
    Object.defineProperty(tn.element, 'clientWidth', { configurable: true, value: 100 })
    await tn.trigger('click')
    expect(w.emitted('select')).toBeUndefined()
    expect(document.body.textContent).toContain('品項a')
    w.unmount()
  })

  it('草稿列帶 data-draft 與「未入帳」，點擊仍 emit select', async () => {
    const w = mountTable(['lunch'])
    const rows = w.findAll('[data-testid="meal-row"]')
    expect(rows[0].attributes('data-draft')).toBeUndefined()
    expect(rows[1].attributes('data-draft')).toBeDefined()
    expect(rows[1].text()).toContain('未入帳')
    await rows[1].trigger('click')
    expect((w.emitted('select')![0][0] as MealEntry).id).toBe('c')
    w.unmount()
  })

  it('標題為「餐別」與九種營養素全名、單位', () => {
    const w = mountTable()
    const heads = w.findAll('thead th').map((h) => h.text())
    expect(heads[0]).toBe('餐別')
    expect(heads).toHaveLength(10)
    expect(heads[1]).toContain('熱量')
    expect(heads[1]).toContain('kcal')
    expect(heads[8]).toContain('鈉')
    expect(heads[8]).toContain('mg')
    w.unmount()
  })
})
