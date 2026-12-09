import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const searchMock = vi.fn()
vi.mock('../lib/diet', async (orig) => ({
  ...(await orig<typeof import('../lib/diet')>()),
  searchFoods: (...a: unknown[]) => searchMock(...a),
}))

import FoodRefField from './FoodRefField.vue'
import MealFields from './fields/MealFields.vue'
import type { Food } from '../lib/diet'
import { rememberFood } from '../lib/foodCache'
import { itemDef } from '../lib/items/registry'
import { blankMealForm, newFoodOptions, type MealFormValue } from '../lib/mealForm'
import NewFoodFields from './fields/NewFoodFields.vue'

const nut = (energy: string) => ({
  energy, protein: '1', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
})
const food = (over: Partial<Food> = {}): Food => ({
  id: 'f2', kind: 'food', owner: 'me', name: '無糖豆漿', aliases: '', category: '', description: '', brand: '統一',
  base_amount: '100', base_unit: 'ml', nutrients: nut('35'), source: 'user', looked_up_at: null,
  status: 'active', units: [{ name: '瓶', amount: '400' }], ingredients: [], ...over,
})
const value = (over: Partial<MealFormValue> = {}): MealFormValue => ({
  ...blankMealForm([]),
  eaten_at: '2026-11-26T12:30',
  nutrients: nut('100'),
  ...over,
})

// 受控掛載：每次 update:modelValue 都寫回 props，與父層 v-model 相同
function mountField(props: Record<string, unknown>) {
  const w: VueWrapper = mount(FoodRefField, {
    props: {
      hasComponents: false,
      ...props,
      'onUpdate:modelValue': (v: MealFormValue) => w.setProps({ modelValue: v }),
    } as never,
    attachTo: document.body,
  })
  return w
}
const current = (w: VueWrapper) => (w.props() as { modelValue: MealFormValue }).modelValue
const settle = async () => {
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
}

describe('FoodRefField', () => {
  beforeEach(() => {
    searchMock.mockReset()
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    document.body.innerHTML = ''
  })

  it('typing @豆漿 opens list', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountField({ modelValue: value() })
    await w.find('input[name="name"]').setValue('豆')
    await settle()
    expect(w.find('[role="listbox"]').exists()).toBe(false)
    await w.find('input[name="name"]').setValue('@豆漿')
    await settle()
    expect(searchMock).toHaveBeenCalledWith('豆漿', expect.anything())
    expect(w.find('[role="listbox"]').exists()).toBe(true)
    expect(current(w).name).toBe('@豆漿')
  })

  it('combobox 以 aria-controls 指向清單、aria-activedescendant 指向目前項目', async () => {
    searchMock.mockResolvedValue({ foods: [food({ id: 'a', name: '豆漿A' }), food({ id: 'b', name: '豆漿B' })], hasMore: false })
    const w = mountField({ modelValue: value() })
    const input = w.find('input[name="name"]')
    const el = input.element as HTMLInputElement
    expect(el.getAttribute('aria-expanded')).toBe('false')
    expect(el.hasAttribute('aria-controls')).toBe(false)
    expect(el.hasAttribute('aria-activedescendant')).toBe(false)
    await input.setValue('@豆漿')
    await settle()
    const list = w.find('[role="listbox"]').element
    const options = w.findAll('[role="option"]').map((o) => o.element)
    expect(el.getAttribute('aria-expanded')).toBe('true')
    expect(el.getAttribute('aria-controls')).toBe(list.id)
    expect(el.getAttribute('aria-activedescendant')).toBe(options[0].id)
    await input.trigger('keydown', { key: 'ArrowDown' })
    expect(el.getAttribute('aria-activedescendant')).toBe(options[1].id)
    expect(options[1].getAttribute('aria-selected')).toBe('true')
    await input.trigger('keydown', { key: 'Escape' })
    expect(el.getAttribute('aria-expanded')).toBe('false')
    expect(el.hasAttribute('aria-activedescendant')).toBe(false)
  })

  // 清單以 fixed 定位浮在品名欄上方：不被捲動容器（修改彈窗的內容區 overflow-y: auto）裁掉；
  // 底邊對齊品名欄上緣，高度不超過上方可用空間
  it('清單以 fixed 定位在品名欄上方，不受捲動容器裁切', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountField({ modelValue: value() })
    const anchor = w.find('.anchor').element as HTMLElement
    vi.spyOn(anchor, 'getBoundingClientRect').mockReturnValue({ top: 300, left: 20, width: 340, bottom: 344, right: 360, height: 44, x: 20, y: 300, toJSON: () => ({}) })
    await w.find('input[name="name"]').setValue('@豆漿')
    await settle()
    const style = (w.find('.pop').element as HTMLElement).style
    expect(style.position).toBe('fixed')
    expect(style.left).toBe('20px')
    expect(style.width).toBe('340px')
    expect(style.bottom).toBe(`${window.innerHeight - 300 + 4}px`)
    expect(style.maxHeight).toBe('292px')
  })

  it('pick replaces @query with food name and shows chip 引用 名稱（我的食品）', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountField({ modelValue: value() })
    await w.find('input[name="name"]').setValue('@豆漿')
    await settle()
    await w.find('[role="option"]').trigger('click')
    expect(current(w).name).toBe('無糖豆漿')
    expect(current(w).food).toEqual({ id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' })
    expect(w.find('[role="listbox"]').exists()).toBe(false)
    expect(w.find('[data-testid="food-chip"]').text()).toContain('引用 無糖豆漿（我的食品）')
  })

  it('鍵盤：↓ 移動、Enter 選取、Esc 關閉並保留文字', async () => {
    searchMock.mockResolvedValue({ foods: [food({ id: 'a', name: '豆漿A' }), food({ id: 'b', name: '豆漿B', owner: 'tfda' })], hasMore: false })
    const w = mountField({ modelValue: value() })
    const input = w.find('input[name="name"]')
    await input.setValue('早餐@豆漿')
    await settle()
    await input.trigger('keydown', { key: 'Escape' })
    expect(w.find('[role="listbox"]').exists()).toBe(false)
    expect(current(w).name).toBe('早餐@豆漿')
    await input.setValue('早餐@豆')
    await settle()
    await input.trigger('keydown', { key: 'ArrowDown' })
    await input.trigger('keydown', { key: 'Enter' })
    expect(current(w).name).toBe('豆漿B')
    expect(current(w).food).toMatchObject({ id: 'b', owner: 'tfda' })
    expect(w.find('[data-testid="food-chip"]').text()).toContain('引用 豆漿B（衛福部）')
  })

  it('unit not in food resets to base amount', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountField({ modelValue: value({ quantity: '1', unit: '碗' }) })
    await w.find('input[name="name"]').setValue('@豆漿')
    await settle()
    await w.find('[role="option"]').trigger('click')
    expect(current(w)).toMatchObject({ quantity: '100', unit: 'ml' })
    expect(current(w).nutrients.energy).toBe('35')
  })

  it('chip ✕ keeps nutrients editable, custom true', async () => {
    const f = food()
    rememberFood(f)
    const ref = { ...value({ name: '無糖豆漿', quantity: '200', unit: 'ml', nutrients: nut('70') }), food: { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' as const } }
    const w: VueWrapper = mount(MealFields, {
      props: { modelValue: ref, 'onUpdate:modelValue': (v: MealFormValue) => w.setProps({ modelValue: v }) } as never,
    })
    await flushPromises()
    expect(w.find('[name="nutrient_energy"]').attributes('disabled')).toBeDefined()
    expect(w.find('select[name="unit"]').exists()).toBe(true)
    await w.find('[data-testid="food-chip"] button').trigger('click')
    const v = (w.props() as { modelValue: MealFormValue }).modelValue
    expect(v.custom).toBe(true)
    expect(v.food).toBeNull()
    expect(v.nutrients.energy).toBe('70')
    expect(w.find('[name="nutrient_energy"]').attributes('disabled')).toBeUndefined()
    expect((w.find('[name="nutrient_energy"]').element as HTMLInputElement).value).toBe('70')
    expect(w.find('input[name="unit"]').exists()).toBe(true)
    expect(w.find('[data-testid="food-chip"]').exists()).toBe(false)
  })

  it('breakdown asks before ref', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const comp = { id: 'c1', name: '麵', food_id: null, quantity: '1', unit: '份', nutrients: nut('300'), source: 'user' }
    const w = mountField({ modelValue: value({ name: '', components: [comp] }), hasComponents: true })
    await w.find('input[name="name"]').setValue('@豆漿')
    await settle()
    await w.find('[role="option"]').trigger('click')
    expect(current(w).food).toBeNull()
    expect(w.text()).toContain('改為引用食品會移除拆解明細')
    // 取消：不套用
    await w.findAll('button').find((b) => b.text() === '取消')!.trigger('click')
    expect(current(w).food).toBeNull()
    expect(current(w).components).toHaveLength(1)
    expect(w.text()).not.toContain('改為引用食品會移除拆解明細')

    await w.find('input[name="name"]').setValue('@豆漿')
    await settle()
    await w.find('[role="option"]').trigger('click')
    await w.findAll('button').find((b) => b.text() === '確定')!.trigger('click')
    expect(current(w).food?.id).toBe('f2')
    expect(current(w).components).toBeNull()
    expect(current(w).name).toBe('無糖豆漿')
  })

  it('new_foods match listed first with （新食品）', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountField({ modelValue: value(), newFoods: [{ ref: 'n', name: '自製豆漿' }, { ref: 'm', name: '蛋餅' }] })
    await w.find('input[name="name"]').setValue('@豆漿')
    await settle()
    const opts = w.findAll('[role="option"]')
    expect(opts).toHaveLength(2)
    expect(opts[0].text()).toContain('自製豆漿（新食品）')
    await opts[0].trigger('click')
    expect(current(w).food).toEqual({ id: null, ref: 'n', name: '自製豆漿', owner: 'new' })
    expect(w.find('[data-testid="food-chip"]').text()).toContain('引用 自製豆漿（新食品）')
  })

  it('引用新食品：單位不在新食品中時改為基準量，營養依新食品換算', async () => {
    searchMock.mockResolvedValue({ foods: [], hasMore: false })
    const newFoods = newFoodOptions([
      { ref: 'n', save: true, food: { name: '自製豆漿', brand: '', base_amount: '250', base_unit: 'ml', nutrients: nut('80'), units: [{ name: '杯', amount: '250' }] } },
    ])
    const w: VueWrapper = mount(MealFields, {
      props: { modelValue: value({ quantity: '1', unit: '碗' }), newFoods, 'onUpdate:modelValue': (v: MealFormValue) => w.setProps({ modelValue: v }) } as never,
    })
    await w.find('input[name="name"]').setValue('@豆漿')
    await settle()
    await w.find('[role="option"]').trigger('click')
    const v = (w.props() as { modelValue: MealFormValue }).modelValue
    expect(v).toMatchObject({ quantity: '250', unit: 'ml', food: { id: null, ref: 'n', owner: 'new' } })
    expect((w.find('[name="nutrient_energy"]').element as HTMLInputElement).value).toBe('80')
    expect(w.find('select[name="unit"]').findAll('option').map((o) => o.text())).toEqual(['ml', '杯'])
    await w.find('select[name="unit"]').setValue('杯')
    await w.find('[name="quantity"]').setValue('2')
    expect((w.find('[name="nutrient_energy"]').element as HTMLInputElement).value).toBe('160')
  })

  it('確認移除明細時外部換了值：確認消失，不套用到新的值', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const comp = { id: 'c1', name: '麵', food_id: null, quantity: '1', unit: '份', nutrients: nut('300'), source: 'user' }
    const w = mountField({ modelValue: value({ components: [comp] }), hasComponents: true })
    await w.find('input[name="name"]').setValue('@豆漿')
    await settle()
    await w.find('[role="option"]').trigger('click')
    expect(w.text()).toContain('改為引用食品會移除拆解明細')
    const other = value({ name: '另一筆', components: [comp] })
    await w.setProps({ modelValue: other })
    expect(w.text()).not.toContain('改為引用食品會移除拆解明細')
    expect(current(w)).toBe(other)
  })

  it('待確認的選取回報 invalid：出現時 true，取消、確定或外部換值後 false', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const comp = { id: 'c1', name: '麵', food_id: null, quantity: '1', unit: '份', nutrients: nut('300'), source: 'user' }
    const w = mountField({ modelValue: value({ components: [comp] }), hasComponents: true })
    const pickAgain = async () => {
      await w.find('input[name="name"]').setValue('@豆漿')
      await settle()
      await w.find('[role="option"]').trigger('click')
    }
    await pickAgain()
    expect(w.emitted('invalid')).toEqual([[true]])
    await w.findAll('button').find((b) => b.text() === '取消')!.trigger('click')
    expect(w.emitted('invalid')).toEqual([[true], [false]])
    await w.setProps({ modelValue: value({ components: [comp] }) })
    await pickAgain()
    await w.setProps({ modelValue: value({ name: '另一筆', components: [comp] }) })
    expect(w.emitted('invalid')).toEqual([[true], [false], [true], [false]])
    await pickAgain()
    await w.findAll('button').find((b) => b.text() === '確定')!.trigger('click')
    expect(w.emitted('invalid')!.at(-1)).toEqual([false])
  })

  it('確認列的按鈕隨欄位停用', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const comp = { id: 'c1', name: '麵', food_id: null, quantity: '1', unit: '份', nutrients: nut('300'), source: 'user' }
    const w = mountField({ modelValue: value({ components: [comp] }), hasComponents: true })
    await w.find('input[name="name"]').setValue('@豆漿')
    await settle()
    await w.find('[role="option"]').trigger('click')
    await w.setProps({ disabled: true })
    expect(w.findAll('button').find((b) => b.text() === '確定')!.attributes('disabled')).toBeDefined()
    expect(w.findAll('button').find((b) => b.text() === '取消')!.attributes('disabled')).toBeDefined()
  })

  it('輸入法組字中不開清單，組字結束後才搜尋', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountField({ modelValue: value() })
    const input = w.find('input[name="name"]')
    await input.trigger('compositionstart')
    await input.setValue('@豆漿')
    await settle()
    expect(w.find('[role="listbox"]').exists()).toBe(false)
    expect(searchMock).not.toHaveBeenCalled()
    await input.trigger('compositionend')
    await settle()
    expect(searchMock).toHaveBeenCalledWith('豆漿', expect.anything())
    expect(w.find('[role="listbox"]').exists()).toBe(true)
  })

  // Safari／WebKit：compositionend 先發出，確認組字的 Enter 隨後送出，isComposing 為 false、keyCode 為 229
  it('compositionend 之後的輸入法 Enter（keyCode 229）不選取', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountField({ modelValue: value() })
    const input = w.find('input[name="name"]')
    await input.trigger('compositionstart')
    await input.setValue('@豆漿')
    await input.trigger('compositionend')
    await settle()
    expect(w.find('[role="listbox"]').exists()).toBe(true)
    const e = new KeyboardEvent('keydown', { key: 'Enter', keyCode: 229, isComposing: false, bubbles: true, cancelable: true })
    input.element.dispatchEvent(e)
    await flushPromises()
    expect(e.defaultPrevented).toBe(false)
    expect(current(w).food).toBeFalsy()
    expect(current(w).name).toBe('@豆漿')
  })

  it('清單沒有項目時（搜尋中）↑↓ 不攔截', async () => {
    searchMock.mockReturnValue(new Promise(() => {}))
    const w = mountField({ modelValue: value() })
    const input = w.find('input[name="name"]')
    await input.setValue('@豆漿')
    await settle()
    expect(w.text()).toContain('搜尋中…')
    const e = new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true })
    input.element.dispatchEvent(e)
    expect(e.defaultPrevented).toBe(false)
  })

  it('來源未知時晶片不顯示來源', () => {
    const ref = { ...value({ name: '牛肉麵' }), food: { id: 'unknown-id', ref: null, name: '牛肉麵', owner: null } }
    const w = mountField({ modelValue: ref })
    expect(w.find('[data-testid="food-chip"]').text()).toBe('引用 牛肉麵')
  })

  it('停用時不開清單、✕ 停用；錯誤顯示在欄位下', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const ref = { ...value({ name: '無糖豆漿' }), food: { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' as const } }
    const w = mountField({ modelValue: ref, disabled: true, error: '找不到這個食品' })
    expect(w.find('input[name="name"]').attributes('disabled')).toBeDefined()
    expect(w.find('[data-testid="food-chip"] button').attributes('disabled')).toBeDefined()
    expect(w.text()).toContain('找不到這個食品')
    expect(w.find('input[name="name"]').attributes('aria-invalid')).toBe('true')
  })

  it('卸載時清單一起關閉，結果不會套用', async () => {
    let resolve!: (v: unknown) => void
    searchMock.mockReturnValue(new Promise((r) => (resolve = r)))
    const w = mountField({ modelValue: value() })
    await w.find('input[name="name"]').setValue('@豆漿')
    await vi.advanceTimersByTimeAsync(300)
    w.unmount()
    resolve({ foods: [food()], hasMore: false })
    await flushPromises()
    expect(document.querySelector('[role="listbox"]')).toBeNull()
  })
})

describe('飲食項目定義的表單', () => {
  it('registry 的 form 指向飲食與新食品欄位區', () => {
    expect(itemDef('meal_entry').form).toBe(MealFields)
    expect(itemDef('new_food').form).toBe(NewFoodFields)
  })

  it('新食品欄位區：每次輸入送出新物件', async () => {
    const nf = { ref: 'n', save: true, food: { name: '自製豆漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: nut('40') } }
    const w = mount(NewFoodFields, { props: { modelValue: nf } })
    await w.find('[name="name"]').setValue('自製米漿')
    const last = w.emitted('update:modelValue')!.at(-1)![0] as typeof nf
    expect(last.food.name).toBe('自製米漿')
    expect(last).not.toBe(nf)
    expect(nf.food.name).toBe('自製豆漿')
    await w.find('[name="nutrient_energy"]').setValue('50')
    expect((w.emitted('update:modelValue')!.at(-1)![0] as typeof nf).food.nutrients.energy).toBe('50')
    await w.find('[name="save"]').setValue(false)
    expect((w.emitted('update:modelValue')!.at(-1)![0] as typeof nf).save).toBe(false)
  })

  describe('原值比對', () => {
    const fieldOf = (w: VueWrapper, selector: string) => w.find(selector).element.closest('.ff')!
    const markText = (w: VueWrapper, selector: string) => fieldOf(w, selector).querySelector('.orig')?.textContent ?? ''
    const lastValue = (w: VueWrapper) => w.emitted('update:modelValue')!.at(-1)![0] as MealFormValue

    it('飲食：品名、份量、營養素以紀錄的欄位文字顯示原值', () => {
      const cur = value({ name: '新名', quantity: '2', unit: '碗', nutrients: { ...nut('100'), protein: '8' } })
      const w = mount(MealFields, {
        props: { modelValue: cur, original: { name: '舊名', quantity: '1', unit: '碗', nutrients: { ...nut('100'), protein: '5' } } },
      })
      expect(markText(w, 'input[name="name"]')).toContain('原本：舊名')
      expect(markText(w, 'input[name="quantity"]')).toContain('原本：1 碗')
      expect(fieldOf(w, 'input[name="unit"]').classList).not.toContain('changed')
      expect(markText(w, 'input[name="nutrient_protein"]')).toContain('原本：5 g')
      expect(fieldOf(w, 'input[name="nutrient_energy"]').classList).not.toContain('changed')
    })

    it('飲食：只改單位時標示單位欄', () => {
      const w = mount(MealFields, { props: { modelValue: value({ quantity: '1', unit: '份' }), original: { quantity: '1', unit: '碗' } } })
      expect(fieldOf(w, 'input[name="unit"]').classList).toContain('changed')
      expect(fieldOf(w, 'input[name="quantity"]').classList).not.toContain('changed')
    })

    it('飲食：還原營養素只改這一項', async () => {
      const cur = value({ nutrients: { ...nut('100'), protein: '8', fat: '3' } })
      const w = mount(MealFields, { props: { modelValue: cur, original: { nutrients: { ...nut('100'), protein: '5', fat: '0' } } } })
      ;(fieldOf(w, 'input[name="nutrient_protein"]').querySelector('button.restore') as HTMLButtonElement).click()
      const v = lastValue(w)
      expect(v.nutrients.protein).toBe('5')
      expect(v.nutrients.fat).toBe('3')
    })

    it('飲食：還原品名', async () => {
      const w = mount(MealFields, { props: { modelValue: value({ name: '新名' }), original: { name: '舊名' } } })
      ;(fieldOf(w, 'input[name="name"]').querySelector('button.restore') as HTMLButtonElement).click()
      expect(lastValue(w).name).toBe('舊名')
    })

    it('新食品：名稱與營養素顯示原值，還原只改該欄', () => {
      const nf = { ref: 'n', save: true, food: { name: '自製米漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: nut('50') } }
      const w = mount(NewFoodFields, { props: { modelValue: nf, original: { food: { ...nf.food, name: '自製豆漿', nutrients: nut('40') } } } })
      expect(markText(w, 'input[name="name"]')).toContain('原本：自製豆漿')
      expect(markText(w, 'input[name="nutrient_energy"]')).toContain('原本：40')
      ;(fieldOf(w, 'input[name="name"]').querySelector('button.restore') as HTMLButtonElement).click()
      const last = w.emitted('update:modelValue')!.at(-1)![0] as typeof nf
      expect(last.food.name).toBe('自製豆漿')
      expect(last.food.nutrients.energy).toBe('50')
    })

    it('新食品：「加入食品資料庫」與原值不同時標示並可還原', () => {
      const nf = { ref: 'n', save: false, food: { name: '自製米漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: nut('50') } }
      const w = mount(NewFoodFields, { props: { modelValue: nf, original: { save: true } } })
      const box = w.find('input[name="save"]').element.closest('.ff')!
      expect(box.classList).toContain('changed')
      expect(box.querySelector('.orig')!.textContent).toContain('原本：加入')
      ;(box.querySelector('button.restore') as HTMLButtonElement).click()
      expect((w.emitted('update:modelValue')!.at(-1)![0] as typeof nf).save).toBe(true)
    })
  })
})
