import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'

vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: () => new Promise(() => {}),
}))

import MealFields from './MealFields.vue'
import { blankMealForm, type MealFormValue } from '../../lib/mealForm'
import type { MealComponent } from '../../lib/diet'

const nut = (energy: string) => ({
  energy, protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
})
const comp = (): MealComponent => ({ name: '白飯', food_id: null, food_name: null, owner: null, quantity: '1', unit: '碗', nutrients: nut('280'), source: 'user' })

let w: VueWrapper
afterEach(() => w?.unmount())
const last = () => w.emitted('update:modelValue')!.at(-1)![0] as MealFormValue
const seg = (label: string) => w.findAll('.mode button').find((b) => b.text() === label)!

describe('MealFields 營養素／明細切換', () => {
  it('沒有明細時選取營養素', () => {
    w = mount(MealFields, { props: { modelValue: { ...blankMealForm([]), name: '便當' } } })
    expect(seg('營養素').attributes('aria-pressed')).toBe('true')
    expect(seg('明細').attributes('aria-pressed')).toBe('false')
    expect(w.find('input[name="nutrient_energy"]').exists()).toBe(true)
  })

  it('切到明細：空白表單的明細為空，顯示加一項', async () => {
    w = mount(MealFields, { props: { modelValue: { ...blankMealForm([]), name: '便當' } } })
    await seg('明細').trigger('click')
    expect(last().components).toEqual([])
    await w.setProps({ modelValue: last() })
    expect(seg('明細').attributes('aria-pressed')).toBe('true')
    expect(w.text()).toContain('＋ 加一項')
    expect(w.find('input[name="nutrient_energy"]').exists()).toBe(false)
  })

  it('切回營養素：營養為合計並改為自訂', async () => {
    w = mount(MealFields, { props: { modelValue: { ...blankMealForm([]), name: '便當', components: [comp(), comp()] } } })
    await seg('營養素').trigger('click')
    expect(last()).toMatchObject({ components: null, custom: true })
    expect(last().nutrients.energy).toBe('560')
  })

  it('點選目前的模式不送出', async () => {
    w = mount(MealFields, { props: { modelValue: blankMealForm([]) } })
    await seg('營養素').trigger('click')
    expect(w.emitted('update:modelValue')).toBeUndefined()
  })

  it('停用時兩段都停用', () => {
    w = mount(MealFields, { props: { modelValue: blankMealForm([]), disabled: true } })
    expect(seg('營養素').attributes('disabled')).toBeDefined()
    expect(seg('明細').attributes('disabled')).toBeDefined()
  })

  it('空明細的錯誤顯示在明細區', () => {
    w = mount(MealFields, {
      props: { modelValue: { ...blankMealForm([]), components: [] }, errors: { components: '至少要有一項明細' } },
    })
    expect(w.find('.mode-panel').text()).toContain('至少要有一項明細')
    expect((w.vm as unknown as { errorKeys: string[] }).errorKeys).toContain('components')
  })
})

describe('MealFields 內容區的群組名稱', () => {
  it('營養素與明細內容各有群組名稱', async () => {
    w = mount(MealFields, { props: { modelValue: blankMealForm([]) } })
    expect(w.find('[role="group"][aria-label="營養素"]').exists()).toBe(true)
    await w.setProps({ modelValue: { ...blankMealForm([]), components: [comp()] } })
    expect(w.find('[role="group"][aria-label="明細"]').exists()).toBe(true)
  })
})
