import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import MealComponentsEditor from './MealComponentsEditor.vue'
import type { Food, MealComponent, Nutrients } from '../lib/diet'

const nut = (energy: string, protein = '1'): Nutrients => ({
  energy, protein, fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
})
const comps = (): MealComponent[] => [
  { id: 'c1', name: '高麗菜', food_id: 't1', food_name: '高麗菜', owner: 'tfda', quantity: '150', unit: 'g', nutrients: nut('34.5', '1.5'), source: 'tfda' },
  { id: 'c2', name: '紅蘿蔔', food_id: 't2', food_name: '紅蘿蔔', owner: 'tfda', quantity: '20', unit: 'g', nutrients: nut('7.8', '0.2'), source: 'tfda' },
  { id: 'c3', name: '沙拉油', food_id: null, food_name: null, owner: null, quantity: '10', unit: 'g', nutrients: nut('88.4', '0'), source: 'estimate' },
]
const tfdaFood = (over: Partial<Food> = {}): Food => ({
  id: 't9', kind: 'food', owner: 'tfda', name: '洋蔥', aliases: '', category: '蔬菜類', description: '', brand: '',
  base_amount: '100', base_unit: 'g', nutrients: nut('42', '1'), source: 'tfda', source_urls: [], looked_up_at: null,
  status: 'active', units: [], ingredients: [], ...over,
})

const mountEditor = (list = comps()) =>
  mount(MealComponentsEditor, { props: { modelValue: list, entryName: '炒高麗菜' }, attachTo: document.body })
const rows = (w: ReturnType<typeof mountEditor>) => w.findAll('[data-testid="component-row"]')
const total = (w: ReturnType<typeof mountEditor>) => w.find('[data-testid="components-total"]')
const cell = (row: { find: (s: string) => { text: () => string } }, key: string) => row.find(`[data-col="${key}"]`).text()
const button = (w: ReturnType<typeof mountEditor>, text: string) => w.findAll('button').find((b) => b.text() === text)
const lastModel = (w: ReturnType<typeof mountEditor>) => w.emitted('update:modelValue')!.at(-1)![0] as MealComponent[]

describe('MealComponentsEditor', () => {
  let w: ReturnType<typeof mountEditor> | undefined
  beforeEach(() => {
    apiMock.mockReset()
  })
  afterEach(() => {
    w?.unmount()
    w = undefined
    vi.useRealTimers()
  })

  it('每項顯示名稱、用量與來源標籤，合計為各項加總', () => {
    w = mountEditor()
    expect(rows(w)).toHaveLength(3)
    expect(rows(w)[0].text()).toContain('高麗菜')
    expect((rows(w)[0].find('input').element as HTMLInputElement).value).toBe('150')
    expect(rows(w)[0].text()).toContain('g')
    expect(rows(w)[0].text()).toContain('衛福部')
    expect(rows(w)[2].text()).toContain('模型估算')
    expect(cell(total(w), 'energy')).toBe('130.7')
  })

  it('高麗菜用量 150 → 300：該項與合計營養更新，emit 新明細', async () => {
    w = mountEditor()
    await rows(w)[0].find('input').setValue('300')
    expect(cell(rows(w)[0], 'energy')).toBe('69')
    expect(cell(total(w), 'energy')).toBe('165.2')
    const list = lastModel(w)
    expect(list[0].quantity).toBe('300')
    expect(list[0].nutrients.energy).toBe('69')
    expect(list[0].nutrients.protein).toBe('3')
    expect(list[1]).toEqual(comps()[1])
  })

  it('用量改回原值時營養回到原本的數字（以原始用量換算，不累積誤差）', async () => {
    w = mountEditor()
    const input = rows(w)[0].find('input')
    await input.setValue('1')
    await input.setValue('150')
    expect(lastModel(w)[0].nutrients.energy).toBe('34.5')
  })

  it('用量不是正數：顯示欄位錯誤、不重算也不 emit', async () => {
    w = mountEditor()
    await rows(w)[0].find('input').setValue('abc')
    expect(w.find('[data-testid="component-errors"]').text()).toBe('高麗菜：請輸入大於 0 的數量')
    expect(rows(w)[0].find('input').attributes('aria-invalid')).toBe('true')
    const box = w.get('[data-testid="component-errors"]')
    expect(box.attributes('role')).toBe('alert')
    expect(box.find('ul').attributes('role')).toBeUndefined()
    expect(box.findAll('ul > li')).toHaveLength(1)
    const describedby = rows(w)[0].find('input').attributes('aria-describedby')!
    expect(w.find(`#${describedby}`).text()).toBe('高麗菜：請輸入大於 0 的數量')
    expect(cell(total(w), 'energy')).toBe('130.7')
    expect(w.emitted('update:modelValue')).toBeUndefined()
    await rows(w)[0].find('input').setValue('0')
    expect(w.find('[data-testid="component-errors"]').text()).toContain('請輸入大於 0 的數量')
    expect(w.emitted('update:modelValue')).toBeUndefined()
    expect(w.emitted('invalid')!.at(-1)).toEqual([true])
  })

  it('刪除一項：合計減少，emit 剩下的明細', async () => {
    w = mountEditor()
    await rows(w)[2].find('[data-testid="component-remove"]').trigger('click')
    expect(rows(w)).toHaveLength(2)
    expect(cell(total(w), 'energy')).toBe('42.3')
    expect(lastModel(w).map((c) => c.name)).toEqual(['高麗菜', '紅蘿蔔'])
  })

  it('只剩一項時不能刪除', async () => {
    w = mountEditor(comps().slice(0, 1))
    expect(rows(w)[0].find('[data-testid="component-remove"]').attributes('disabled')).toBeDefined()
  })

  it('加一項：以 scope=all 搜尋，選衛福部食品後新增一列（預設 100 g）', async () => {
    vi.useFakeTimers()
    apiMock.mockResolvedValue({ foods: [tfdaFood()] })
    w = mountEditor()
    await button(w, '＋ 加一項')!.trigger('click')
    await w.find('input[type="search"]').setValue('洋蔥')
    vi.advanceTimersByTime(300)
    await flushPromises()
    expect(String(apiMock.mock.calls[0][1])).toContain('scope=all')
    expect(w.find('[data-testid="tfda-tag"]').text()).toBe('衛福部')
    await w.find('[data-testid="food-pick"]').trigger('click')
    expect(rows(w)).toHaveLength(4)
    expect((rows(w)[3].find('input').element as HTMLInputElement).value).toBe('100')
    expect(rows(w)[3].text()).toContain('衛福部')
    const added = lastModel(w)[3]
    expect(added).toMatchObject({ name: '洋蔥', food_id: 't9', quantity: '100', unit: 'g', source: 'tfda' })
    expect(added.nutrients.energy).toBe('42')
    expect(cell(total(w), 'energy')).toBe('172.7')
  })

  it('加一項選我的食品：預設為該食品的基準份量與單位', async () => {
    vi.useFakeTimers()
    apiMock.mockResolvedValue({ foods: [tfdaFood({ id: 'm1', owner: 'me', name: '自製醬', base_amount: '1', base_unit: '匙', source: 'label', nutrients: nut('20') })] })
    w = mountEditor()
    await button(w, '＋ 加一項')!.trigger('click')
    await w.find('input[type="search"]').setValue('醬')
    vi.advanceTimersByTime(300)
    await flushPromises()
    expect(w.find('[data-testid="tfda-tag"]').exists()).toBe(false)
    await w.find('[data-testid="food-pick"]').trigger('click')
    expect(lastModel(w)[3]).toMatchObject({ food_id: 'm1', quantity: '1', unit: '匙', source: 'label' })
  })

  it('手動新增一項需要名稱、用量、單位，營養空白視為 0，來源為 user', async () => {
    w = mountEditor()
    await button(w, '＋ 加一項')!.trigger('click')
    await button(w, '手動輸入')!.trigger('click')
    await button(w, '加入')!.trigger('click')
    expect(w.text()).toContain('請輸入名稱')
    expect(w.text()).toContain('請輸入大於 0 的數量')
    expect(w.text()).toContain('請輸入單位')
    expect(w.emitted('update:modelValue')).toBeUndefined()
    await w.find('[name="comp_name"]').setValue('醬油')
    await w.find('[name="comp_quantity"]').setValue('5')
    await w.find('[name="comp_unit"]').setValue('ml')
    await w.find('[name="comp_nutrient_energy"]').setValue('abc')
    await button(w, '加入')!.trigger('click')
    expect(w.text()).toContain('請輸入數值')
    expect(w.emitted('update:modelValue')).toBeUndefined()
    await w.find('[name="comp_nutrient_energy"]').setValue('3')
    await w.find('[name="comp_nutrient_sodium"]').setValue('280')
    await button(w, '加入')!.trigger('click')
    const added = lastModel(w)[3]
    expect(added).toMatchObject({ name: '醬油', food_id: null, quantity: '5', unit: 'ml', source: 'user' })
    expect(added.nutrients).toEqual({ ...nut('3', '0'), sodium: '280' })
    expect(rows(w)[3].text()).toContain('使用者')
    expect(cell(total(w), 'energy')).toBe('133.7')
  })

  it('disabled 時用量、刪除與加一項都不能操作', () => {
    w = mount(MealComponentsEditor, { props: { modelValue: comps(), entryName: '炒高麗菜', disabled: true } })
    expect(rows(w)[0].find('input').attributes('disabled')).toBeDefined()
    expect(rows(w)[0].find('[data-testid="component-remove"]').attributes('disabled')).toBeDefined()
    expect(button(w, '＋ 加一項')!.attributes('disabled')).toBeDefined()
  })

  it('加一項面板開著時變成 disabled：搜尋、選取、手動輸入、加入都停用，存成組合也停用', async () => {
    vi.useFakeTimers()
    apiMock.mockResolvedValue({ foods: [tfdaFood()] })
    w = mountEditor()
    await button(w, '＋ 加一項')!.trigger('click')
    await w.find('input[type="search"]').setValue('洋蔥')
    vi.advanceTimersByTime(300)
    await flushPromises()
    await w.setProps({ disabled: true })
    expect(w.find('input[type="search"]').attributes('disabled')).toBeDefined()
    expect(w.find('[data-testid="food-pick"]').attributes('disabled')).toBeDefined()
    expect(button(w, '手動輸入')!.attributes('disabled')).toBeDefined()
    expect(button(w, '存成組合')!.attributes('disabled')).toBeDefined()
    await w.find('[data-testid="food-pick"]').trigger('click')
    expect(rows(w)).toHaveLength(3)
    await w.setProps({ disabled: false })
    await button(w, '手動輸入')!.trigger('click')
    await w.setProps({ disabled: true })
    expect(button(w, '加入')!.attributes('disabled')).toBeDefined()
    expect(w.emitted('update:modelValue')).toBeUndefined()
  })

  it('每列與合計都顯示九種營養素，標題為全名與單位', () => {
    w = mountEditor()
    const head = w.find('thead').text()
    expect(head).toContain('膳食纖維')
    expect(head).toContain('mg')
    const order = ['品項', '份量', '熱量', '蛋白質', '脂肪', '飽和脂肪', '反式脂肪', '碳水化合物', '糖', '鈉', '膳食纖維', '來源']
    let pos = -1
    for (const t of order) {
      const at = head.indexOf(t, pos + 1)
      expect(at, t).toBeGreaterThan(pos)
      pos = at
    }
    expect(cell(rows(w)[0], 'protein')).toBe('1.5')
    expect(cell(total(w), 'protein')).toBe('1.7')
    expect(cell(total(w), 'fiber')).toBe('0')
  })

  it('替換中的那一列被刪除：替換面板關閉', async () => {
    w = mountEditor()
    await rows(w)[1].find('[data-testid="component-replace"]').trigger('click')
    await rows(w)[1].find('[data-testid="component-remove"]').trigger('click')
    expect(w.find('section[aria-labelledby$="-replace-title"]').exists()).toBe(false)
    expect(rows(w).some((r) => r.attributes('data-replacing') !== undefined)).toBe(false)
  })

  it('合計列的份量與來源格空白', () => {
    w = mountEditor()
    const cells = total(w).findAll('td')
    expect(cells[0].text()).toBe('合計')
    expect(cells[1].text()).toBe('')
    expect(cells[cells.length - 1].text()).toBe('')
  })

  it('明細表格區域名稱含餐點名稱', () => {
    w = mountEditor()
    expect(w.get('[role="region"]').attributes('aria-label')).toBe('炒高麗菜 明細')
  })

  it('名稱以 TruncatedName 顯示', () => {
    w = mountEditor()
    expect(rows(w)[0].find('[data-testid="truncated-name"]').text()).toBe('高麗菜')
  })

  it('替換中的列標示，FoodPicker 在表格下方，標題為「替換 紅蘿蔔」', async () => {
    w = mountEditor()
    await rows(w)[1].find('[data-testid="component-replace"]').trigger('click')
    expect(rows(w)[1].attributes('data-replacing')).toBeDefined()
    expect(rows(w)[0].attributes('data-replacing')).toBeUndefined()
    expect(w.find('section[aria-labelledby$="-replace-title"] input[type="search"]').exists()).toBe(true)
    expect(rows(w).some((r) => r.find('input[type="search"]').exists())).toBe(false)
    const title = w.get('[data-testid="replace-title"]')
    expect(title.text()).toBe('替換 紅蘿蔔')
    const panel = w.get('section[aria-labelledby$="-replace-title"]')
    expect(panel.attributes('aria-labelledby')).toBe(title.attributes('id'))
    expect(panel.attributes('aria-label')).toBeUndefined()
  })

  it('替換中刪除前面一列：標示與替換面板仍對應同一筆', async () => {
    w = mountEditor()
    await rows(w)[2].find('[data-testid="component-replace"]').trigger('click')
    await rows(w)[0].find('[data-testid="component-remove"]').trigger('click')
    expect(rows(w)).toHaveLength(2)
    expect(rows(w)[1].attributes('data-replacing')).toBeDefined()
    expect(rows(w)[0].attributes('data-replacing')).toBeUndefined()
    expect(w.find('section[aria-labelledby$="-replace-title"]').exists()).toBe(true)
    expect(w.get('[data-testid="replace-title"]').text()).toBe('替換 沙拉油')
  })

  describe('替換', () => {
    const replaceWith = async (row: number, food: Food) => {
      vi.useFakeTimers()
      apiMock.mockResolvedValue({ foods: [food], has_more: false })
      await rows(w!)[row].find('[data-testid="component-replace"]').trigger('click')
      await w!.find('input[type="search"]').setValue(food.name)
      vi.advanceTimersByTime(300)
      await flushPromises()
      await w!.find('[data-testid="food-pick"]').trigger('click')
      await flushPromises()
    }

    it('同單位保留用量並依新食品重算，emit 新明細，其他項不變', async () => {
      w = mountEditor()
      await replaceWith(0, tfdaFood())
      const list = lastModel(w)
      expect(list[0]).toMatchObject({ id: 'c1', name: '洋蔥', food_id: 't9', quantity: '150', unit: 'g', source: 'tfda' })
      expect(list[0].nutrients.energy).toBe('63')
      expect(list[1]).toEqual(comps()[1])
      expect(list[2]).toEqual(comps()[2])
      expect(rows(w)[0].text()).toContain('洋蔥')
      expect(w.find('input[type="search"]').exists()).toBe(false)
      expect(rows(w)[0].find('input').attributes('data-review')).toBeUndefined()
      expect(cell(total(w), 'energy')).toBe('159.2')
      // 換算基準改成新食品：再改用量依洋蔥換算
      await rows(w)[0].find('input').setValue('300')
      expect(cell(rows(w)[0], 'energy')).toBe('126')
    })

    it('新食品沒有原單位時改為基準用量並標示待確認，修改用量後解除', async () => {
      const list = comps()
      list[2] = { ...list[2], unit: '匙', quantity: '2' }
      w = mountEditor(list)
      await replaceWith(2, tfdaFood())
      expect(lastModel(w)[2]).toMatchObject({ name: '洋蔥', quantity: '100', unit: 'g' })
      const input = rows(w)[2].find('input')
      expect(input.attributes('data-review')).toBe('true')
      expect(document.activeElement).toBe(input.element)
      await input.setValue('120')
      expect(rows(w)[2].find('input').attributes('data-review')).toBeUndefined()
    })

    it('原單位為新食品的換算單位時保留並以單位量換算', async () => {
      const list = comps()
      list[0] = { ...list[0], unit: '顆', quantity: '2' }
      w = mountEditor(list)
      await replaceWith(0, tfdaFood({ units: [{ name: '顆', amount: '150' }] }))
      expect(lastModel(w)[0]).toMatchObject({ quantity: '2', unit: '顆' })
      expect(lastModel(w)[0].nutrients.energy).toBe('126')
    })

    it('取消替換或按 Esc 時焦點回到該項的替換鈕；選取後（不需確認）也回到替換鈕', async () => {
      w = mountEditor()
      await rows(w)[1].find('[data-testid="component-replace"]').trigger('click')
      await button(w, '取消')!.trigger('click')
      await flushPromises()
      expect(document.activeElement).toBe(rows(w)[1].find('[data-testid="component-replace"]').element)
      await rows(w)[1].find('[data-testid="component-replace"]').trigger('click')
      await w.find('input[type="search"]').trigger('keydown', { key: 'Escape' })
      await flushPromises()
      expect(w.find('input[type="search"]').exists()).toBe(false)
      expect(document.activeElement).toBe(rows(w)[1].find('[data-testid="component-replace"]').element)
      await replaceWith(0, tfdaFood())
      expect(document.activeElement).toBe(rows(w)[0].find('[data-testid="component-replace"]').element)
    })

    it('加一項取消或選取後焦點回到「＋ 加一項」', async () => {
      vi.useFakeTimers()
      apiMock.mockResolvedValue({ foods: [tfdaFood()], has_more: false })
      w = mountEditor()
      await button(w, '＋ 加一項')!.trigger('click')
      await button(w, '取消')!.trigger('click')
      await flushPromises()
      expect(document.activeElement).toBe(button(w, '＋ 加一項')!.element)
      await button(w, '＋ 加一項')!.trigger('click')
      await w.find('input[type="search"]').setValue('洋蔥')
      vi.advanceTimersByTime(300)
      await flushPromises()
      await w.find('[data-testid="food-pick"]').trigger('click')
      await flushPromises()
      expect(document.activeElement).toBe(button(w, '＋ 加一項')!.element)
    })

    it('替換面板與加一項同時只開一個', async () => {
      w = mountEditor()
      await button(w, '＋ 加一項')!.trigger('click')
      expect(w.findAll('input[type="search"]')).toHaveLength(1)
      await rows(w)[1].find('[data-testid="component-replace"]').trigger('click')
      expect(w.findAll('input[type="search"]')).toHaveLength(1)
      expect(w.find('section[aria-labelledby$="-replace-title"]').exists()).toBe(true)
      await rows(w)[0].find('[data-testid="component-replace"]').trigger('click')
      expect(w.findAll('input[type="search"]')).toHaveLength(1)
      expect(w.find('section[aria-labelledby$="-replace-title"]').exists()).toBe(true)
      await button(w, '＋ 加一項')!.trigger('click')
      expect(w.find('section[aria-labelledby$="-replace-title"]').exists()).toBe(false)
      expect(w.findAll('input[type="search"]')).toHaveLength(1)
    })

    it('disabled 時替換鈕停用；面板開著時變成 disabled，選取不改動明細', async () => {
      vi.useFakeTimers()
      apiMock.mockResolvedValue({ foods: [tfdaFood()], has_more: false })
      w = mountEditor()
      await rows(w)[0].find('[data-testid="component-replace"]').trigger('click')
      await w.find('input[type="search"]').setValue('洋蔥')
      vi.advanceTimersByTime(300)
      await flushPromises()
      await w.setProps({ disabled: true })
      expect(rows(w)[1].find('[data-testid="component-replace"]').attributes('disabled')).toBeDefined()
      await w.find('[data-testid="food-pick"]').trigger('click')
      expect(w.emitted('update:modelValue')).toBeUndefined()
      expect(rows(w)[0].text()).toContain('高麗菜')
    })

    it('只剩一項時仍可替換', async () => {
      w = mountEditor([comps()[0]])
      expect(rows(w)[0].find('[data-testid="component-replace"]').attributes('disabled')).toBeUndefined()
      await replaceWith(0, tfdaFood())
      expect(lastModel(w)).toHaveLength(1)
      expect(lastModel(w)[0].name).toBe('洋蔥')
    })

    it('用量有錯誤的那一項替換後錯誤清除，用量回到最後的有效值', async () => {
      w = mountEditor()
      await rows(w)[0].find('input').setValue('abc')
      expect(w.find('[data-testid="component-errors"]').text()).toContain('請輸入大於 0 的數量')
      await replaceWith(0, tfdaFood())
      expect(w.find('[data-testid="component-errors"]').exists()).toBe(false)
      expect(lastModel(w)[0]).toMatchObject({ name: '洋蔥', quantity: '150' })
      expect(w.emitted('invalid')!.at(-1)![0]).toBe(false)
      expect(cell(total(w), 'energy')).toBe('159.2')
    })
  })

  it('已有 30 項時不顯示加一項', () => {
    const many = Array.from({ length: 30 }, (_, i) => ({ ...comps()[0], id: 'c' + i }))
    w = mountEditor(many)
    expect(button(w, '＋ 加一項')).toBeUndefined()
    w.unmount()
    w = mountEditor(many.slice(0, 29))
    expect(button(w, '＋ 加一項')).toBeDefined()
  })

  it('父層傳入新的明細時重新顯示', async () => {
    w = mountEditor()
    await w.setProps({ modelValue: comps().slice(0, 2) })
    expect(rows(w)).toHaveLength(2)
    expect(cell(total(w), 'energy')).toBe('42.3')
  })

  describe('存成組合', () => {
    it('用畫面上（未儲存）的用量呼叫 from-components，送出中停用、連點只送一次，成功顯示已加入食品資料庫', async () => {
      let resolve!: (v: unknown) => void
      apiMock.mockImplementation(() => new Promise((r) => (resolve = r)))
      w = mountEditor()
      await rows(w)[0].find('input').setValue('300')
      await button(w, '存成組合')!.trigger('click')
      const name = w.find('[name="recipe_name"]')
      expect((name.element as HTMLInputElement).value).toBe('炒高麗菜')
      await name.setValue('家常炒高麗菜')
      const save = button(w, '儲存')!
      await save.trigger('click')
      await save.trigger('click')
      expect(save.attributes('disabled')).toBeDefined()
      expect(apiMock).toHaveBeenCalledTimes(1)
      const [method, path, body] = apiMock.mock.calls[0]
      expect(`${method} ${path}`).toBe('POST /v1/diet/foods/from-components')
      expect(body.name).toBe('家常炒高麗菜')
      expect(body.components[0]).toMatchObject({ name: '高麗菜', food_id: 't1', quantity: '300', unit: 'g' })
      expect(body.components[2]).toMatchObject({ name: '沙拉油', food_id: null, source: 'estimate' })
      resolve(tfdaFood({ id: 'r1', kind: 'recipe', owner: 'me' }))
      await flushPromises()
      expect(w.text()).toContain('已加入食品資料庫')
    })

    it('組合名稱空白時不送出', async () => {
      w = mountEditor()
      await button(w, '存成組合')!.trigger('click')
      await w.find('[name="recipe_name"]').setValue('  ')
      await button(w, '儲存')!.trigger('click')
      expect(w.text()).toContain('請輸入組合名稱')
      expect(apiMock).not.toHaveBeenCalled()
    })

    it('明細有錯誤時不能存成組合', async () => {
      w = mountEditor()
      await rows(w)[0].find('input').setValue('')
      expect(button(w, '存成組合')!.attributes('disabled')).toBeDefined()
    })

    it('失敗時顯示錯誤，可再送出', async () => {
      const { ApiError } = await import('../lib/api')
      apiMock.mockRejectedValueOnce(new ApiError(400, 'invalid', '名稱需為 1 到 100 字')).mockResolvedValueOnce(tfdaFood())
      w = mountEditor()
      await button(w, '存成組合')!.trigger('click')
      await button(w, '儲存')!.trigger('click')
      await flushPromises()
      expect(w.text()).toContain('名稱需為 1 到 100 字')
      await button(w, '儲存')!.trigger('click')
      await flushPromises()
      expect(apiMock).toHaveBeenCalledTimes(2)
      expect(w.text()).toContain('已加入食品資料庫')
    })
  })
})
