import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import FoodFields from './FoodFields.vue'
import { foodFormValue, type FoodFormValue } from '../../lib/foodForm'

const nut = (over: Record<string, string> = {}) => ({
  energy: '0', protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0', ...over,
})
const base = (over: Partial<FoodFormValue> = {}): FoodFormValue =>
  ({ ...foodFormValue({ name: '豆漿', base_amount: '100', base_unit: 'ml', nutrients: nut({ energy: '40' }) }), ...over })

let w: VueWrapper
const last = () => w.emitted('update:modelValue')!.at(-1)![0] as FoodFormValue
const ffOf = (selector: string) => w.find(selector).element.closest('.ff')!
const clickRestore = (selector: string) => (ffOf(selector).querySelector('button.restore') as HTMLButtonElement).click()

beforeEach(() => {
  apiMock.mockReset()
  apiMock.mockImplementation(() => new Promise(() => {}))
})
afterEach(() => w?.unmount())

describe('FoodFields', () => {
  it('每次輸入送出新物件，不保存自己的狀態', async () => {
    const v = base()
    w = mount(FoodFields, { props: { modelValue: v } })
    await w.find('input[name="name"]').setValue('米漿')
    expect(last().name).toBe('米漿')
    expect(v.name).toBe('豆漿')
    await w.find('input[aria-label="脂肪"]').setValue('3')
    expect(last().nutrients.fat).toBe('3')
  })

  it('換算單位的新增、修改與移除都送出新值', async () => {
    w = mount(FoodFields, { props: { modelValue: base({ units: [{ name: '瓶', amount: '400' }] }) } })
    await w.find('input[aria-label="換算單位 1 數量"]').setValue('450')
    expect(last().units).toEqual([{ name: '瓶', amount: '450' }])
    await w.findAll('button').find((b) => b.text() === '新增單位')!.trigger('click')
    expect(last().units).toHaveLength(2)
  })

  it('與原值不同的欄位黃底並顯示原值；還原只改該欄', async () => {
    const cur = base({ name: '新名', nutrients: nut({ energy: '50', fat: '2' }) })
    w = mount(FoodFields, { props: { modelValue: cur, original: base({ name: '舊名', nutrients: nut({ energy: '40', fat: '2' }) }) } })
    expect(ffOf('input[name="name"]').classList).toContain('changed')
    expect(ffOf('input[name="name"]').textContent).toContain('原本：舊名')
    expect(ffOf('input[aria-label="熱量"]').textContent).toContain('原本：40')
    expect(ffOf('input[aria-label="脂肪"]').classList).not.toContain('changed')
    clickRestore('input[aria-label="熱量"]')
    expect(last().nutrients.energy).toBe('40')
    expect(last().name).toBe('新名')
  })

  it('換算單位以整組比對與還原', async () => {
    const cur = base({ units: [{ name: '瓶', amount: '450' }] })
    w = mount(FoodFields, { props: { modelValue: cur, original: base({ units: [{ name: '瓶', amount: '400' }] }) } })
    const box = ffOf('input[aria-label="換算單位 1 數量"]')
    expect(box.classList).toContain('changed')
    ;(box.querySelector('button.restore') as HTMLButtonElement).click()
    expect(last().units).toEqual([{ name: '瓶', amount: '400' }])
  })

  it('沒有原值時不標示', () => {
    w = mount(FoodFields, { props: { modelValue: base({ name: '新名' }) } })
    expect(w.find('.ff.changed').exists()).toBe(false)
  })

  it('食材讀取中送出 blocked，讀完解除', async () => {
    let resolve!: (v: unknown) => void
    apiMock.mockImplementation(() => new Promise((r) => (resolve = r)))
    w = mount(FoodFields, {
      props: { modelValue: base({ kind: 'recipe', ingredients: [{ food_id: 'oil', quantity: '1', unit: 'g' }] }) },
    })
    await flushPromises()
    expect(w.emitted('blocked')!.at(-1)).toEqual([true])
    resolve({ id: 'oil', kind: 'food', owner: 'me', name: '油', brand: '', base_amount: '100', base_unit: 'g', nutrients: nut({ fat: '100' }), source: 'user', looked_up_at: null, status: 'active', units: [], ingredients: [] })
    await flushPromises()
    expect(w.emitted('blocked')!.at(-1)).toEqual([false])
  })

  it('停用時輸入欄與還原停用', () => {
    w = mount(FoodFields, { props: { modelValue: base({ name: '新名' }), original: base(), disabled: true } })
    expect(w.find('input[name="name"]').attributes('disabled')).toBeDefined()
    expect(ffOf('input[name="name"]').querySelector('button.restore')!.hasAttribute('disabled')).toBe(true)
  })

  it('種類與原值不同時標示並可還原', () => {
    w = mount(FoodFields, { props: { modelValue: base({ kind: 'recipe' }), original: base() } })
    const box = ffOf('select[name="kind"]')
    expect(box.classList).toContain('changed')
    expect(box.textContent).toContain('原本：食品')
    ;(box.querySelector('button.restore') as HTMLButtonElement).click()
    expect(last().kind).toBe('food')
  })

  it('父層每次傳回內容相同的新物件時，開著的選擇面板不關閉；內容不同（換項目）時關閉', async () => {
    apiMock.mockImplementation(() => new Promise(() => {}))
    const v = base({ kind: 'recipe', ingredients: [] })
    w = mount(FoodFields, {
      props: {
        modelValue: v,
        // 模擬 SettingsOpFields：每次都以新物件傳回
        'onUpdate:modelValue': (x: FoodFormValue) => w.setProps({ modelValue: JSON.parse(JSON.stringify(x)) }),
      } as never,
    })
    await w.find('[data-testid="ing-add"]').trigger('click')
    expect(w.find('input[type="search"]').exists()).toBe(true)
    await w.find('input[name="name"]').setValue('新組合')
    expect(w.find('input[type="search"]').exists()).toBe(true)
    await w.setProps({ modelValue: base({ kind: 'recipe', name: '另一項' }) })
    expect(w.find('input[type="search"]').exists()).toBe(false)
  })
})
