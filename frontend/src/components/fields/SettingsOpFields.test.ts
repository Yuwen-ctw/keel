import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import SettingsOpFields from './SettingsOpFields.vue'
import { ApiError } from '../../lib/api'
import { resetCatalog } from '../../lib/catalog'
import { catalogCtx } from '../../lib/items/ctx'
import { itemDef } from '../../lib/items/registry'
import { SETTINGS_DEFS, settingsItem, settingsKind, type SettingsItem } from '../../lib/items/settings'
import { settingsOpResult } from '../../lib/settingsEdit'
import type { SettingsOp, SettingsPayload } from '../../lib/settingsOps'

// 設定變更的受控欄位區：以 v-model 掛載，送出內容以 settingsOpResult 整理（與修改彈窗相同），
// 錯誤由 errors 傳入、errorKeys 公開目前顯示在欄位下的錯誤鍵

const cat = (id: string, kind: string, name: string, over: Record<string, unknown> = {}) => ({
  id, kind, name, parent_id: null, status: 'active', merged_into: null, ...over,
})

function route(over: Record<string, () => unknown> = {}) {
  apiMock.mockImplementation(async (method: string, path: string) => {
    for (const k of Object.keys(over)) if (path.startsWith(k)) return over[k]()
    if (path.startsWith('/v1/categories?kind=expense'))
      return { items: [cat('cat1', 'expense', '餐飲'), cat('cat2', 'expense', '交通')] }
    if (path.startsWith('/v1/categories?kind=budget'))
      return {
        items: [
          cat('bud1', 'budget', '日常', { currency: 'TWD' }),
          cat('bud2', 'budget', '美股', { currency: 'USD' }),
          cat('bud3', 'budget', '旅費', { currency: 'USD' }),
        ],
      }
    if (path.startsWith('/v1/categories?kind=income')) return { items: [cat('inc1', 'income', '薪資')] }
    if (path.startsWith('/v1/categories?kind=tag')) return { items: [cat('tag1', 'tag', '出差')] }
    if (path.startsWith('/v1/accounts')) return { items: [] }
    if (path.startsWith('/v1/diet/foods'))
      return { foods: [{ id: 'food9', name: '燕麥', brand: '', owner: 'me' }], has_more: false }
    throw new Error('unexpected ' + method + ' ' + path)
  })
}

interface Mounted {
  w: VueWrapper
  orig: SettingsOp
}
async function mountFields(
  payload: SettingsPayload,
  index = 0,
  extra: { errors?: Record<string, string>; disabled?: boolean } = {},
): Promise<Mounted> {
  const w: VueWrapper = mount(SettingsOpFields, {
    props: {
      modelValue: settingsItem(payload, index),
      errors: extra.errors ?? {},
      disabled: extra.disabled ?? false,
      'onUpdate:modelValue': (v: SettingsItem) => w.setProps({ modelValue: v }),
    } as never,
    attachTo: document.body,
  })
  await flushPromises()
  return { w, orig: payload.ops[index] }
}

const value = (m: Mounted) => (m.w.props() as { modelValue: SettingsItem }).modelValue
// 送出的 op；沒有變動時為 null
const result = (m: Mounted) => settingsOpResult(value(m).op, m.orig)
const validate = (m: Mounted) => SETTINGS_DEFS[settingsKind(m.orig)]?.validate?.(value(m), catalogCtx({})) ?? {}
const errorKeys = (m: Mounted) => (m.w.vm as unknown as { errorKeys: string[] }).errorKeys
const btn = (m: Mounted, text: string) => m.w.findAll('button').find((b) => b.text() === text)
const field = (m: Mounted, label: string) => m.w.findAll('.ff').find((f) => f.find('.lbl').text().startsWith(label))
const optionValues = (m: Mounted, label: string) =>
  field(m, label)!
    .findAll('option')
    .map((o) => (o.element as HTMLOptionElement).value)

beforeEach(() => {
  apiMock.mockReset()
  resetCatalog()
  document.body.innerHTML = ''
  route()
})

describe('SettingsOpFields', () => {
  it('registry 的 form 涵蓋九種設定 op', () => {
    for (const op of ['category_create', 'category_rename', 'category_merge', 'category_archive', 'budget_rule_create', 'nutrient_target_set', 'food_create', 'food_update', 'food_archive'])
      expect(itemDef(`op:${op}`).form).toBe(SettingsOpFields)
  })

  it('改名：送出新名稱', async () => {
    const m = await mountFields({ ops: [{ op: 'category_rename', id: 'cat1', name: '吃飯' }], names: { cat1: '餐飲' } })
    expect(m.w.text()).toContain('餐飲')
    await field(m, '名稱')!.find('input').setValue('外食')
    expect(result(m)).toEqual({ op: 'category_rename', id: 'cat1', name: '外食' })
  })

  it('新增分類規則：標籤無上層、子預算無幣別、頂層預算可選 USD、ref 保留', async () => {
    const m = await mountFields({ ops: [{ op: 'category_create', ref: 'x', kind: 'expense', name: '寵物' }] })
    expect(field(m, '資金性質')).toBeDefined()
    const kind = () => field(m, '種類')!.find('select')
    await kind().setValue('tag')
    expect(field(m, '上層分類')).toBeUndefined()
    expect(field(m, '資金性質')).toBeUndefined()
    await kind().setValue('budget')
    expect(field(m, '幣別')).toBeDefined()
    await field(m, '上層分類')!.find('select').setValue('bud1')
    expect(field(m, '幣別')).toBeUndefined()
    expect(result(m)).toEqual({ op: 'category_create', ref: 'x', kind: 'budget', name: '寵物', parent_id: 'bud1' })

    const m2 = await mountFields({ ops: [{ op: 'category_create', ref: 'y', kind: 'budget', name: '海外' }] })
    expect((field(m2, '幣別')!.find('select').element as HTMLSelectElement).value).toBe('TWD')
    await field(m2, '幣別')!.find('select').setValue('USD')
    expect(result(m2)).toEqual({ op: 'category_create', ref: 'y', kind: 'budget', name: '海外', currency: 'USD' })
  })

  it('合併目標過濾：同種類同幣別、改來源清空、目標空白時驗證不通過', async () => {
    const m = await mountFields({
      ops: [{ op: 'category_merge', id: 'bud2', into: 'bud3' }],
      names: { bud2: '美股', bud3: '旅費' },
    })
    expect(optionValues(m, '合併到')).not.toContain('bud1')
    expect(optionValues(m, '合併到')).toContain('bud3')
    expect(optionValues(m, '合併到')).not.toContain('bud2')
    expect(m.w.findAll('optgroup').map((g) => g.attributes('label'))).toEqual(['支出', '收入', '預算', '標籤'])
    await field(m, '被合併的分類')!.find('select').setValue('cat1')
    expect((field(m, '合併到')!.find('select').element as HTMLSelectElement).value).toBe('')
    expect(optionValues(m, '合併到')).toContain('cat2')
    expect(validate(m)).toEqual({ into: '請選擇合併目標' })
    await m.w.setProps({ errors: validate(m) })
    expect(field(m, '合併到')!.find('.err').text()).toBe('請選擇合併目標')
    await field(m, '合併到')!.find('select').setValue('cat2')
    expect(validate(m)).toEqual({})
    expect(result(m)).toEqual({ op: 'category_merge', id: 'cat1', into: 'cat2' })
  })

  it('扣款規則選項含同草稿新增的分類', async () => {
    const m = await mountFields(
      {
        ops: [
          { op: 'category_create', ref: '旅遊', kind: 'budget', name: '旅遊' },
          { op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'bud1', effective_from: '2026-12-01' },
        ],
      },
      1,
    )
    const opt = field(m, '預算')!.findAll('option').find((o) => o.text() === '旅遊')
    expect((opt!.element as HTMLOptionElement).value).toBe('ref:旅遊')
    expect(field(m, '生效日')!.find('input').attributes('type')).toBe('date')
    await field(m, '預算')!.find('select').setValue('ref:旅遊')
    expect(result(m)).toEqual({
      op: 'budget_rule_create',
      expense_category_id: 'cat1',
      budget_id: 'ref:旅遊',
      effective_from: '2026-12-01',
    })
  })

  it('營養門檻：清空上限後不帶 max', async () => {
    const m = await mountFields({ ops: [{ op: 'nutrient_target_set', nutrient: 'sodium', min: '100', max: '2000' }] })
    expect(field(m, '上限')!.find('.lbl').text()).toContain('mg')
    expect(field(m, '上限')!.find('input').attributes('inputmode')).toBe('decimal')
    await field(m, '上限')!.find('input').setValue('')
    expect(result(m)).toEqual({ op: 'nutrient_target_set', nutrient: 'sodium', min: '100' })
  })

  it('封存食品：以只搜尋自己的 FoodPicker 更換', async () => {
    vi.useFakeTimers()
    try {
      const m = await mountFields({ ops: [{ op: 'food_archive', id: 'food1' }], names: { food1: '吐司' } })
      expect(m.w.text()).toContain('吐司')
      await btn(m, '更換')!.trigger('click')
      await m.w.find('input[type="search"]').setValue('燕')
      vi.advanceTimersByTime(250)
      await flushPromises()
      const call = apiMock.mock.calls.find((c) => String(c[1]).startsWith('/v1/diet/foods'))!
      expect(String(call[1])).not.toContain('scope=')
      await m.w.find('[data-testid="food-pick"]').trigger('click')
      expect(m.w.text()).toContain('燕麥')
      expect(m.w.find('input[type="search"]').exists()).toBe(false)
      expect(result(m)).toEqual({ op: 'food_archive', id: 'food9' })
    } finally {
      vi.useRealTimers()
    }
  })

  it('目前值已封存：select 仍選中，標籤取 names', async () => {
    const m = await mountFields({ ops: [{ op: 'category_archive', id: 'old1' }], names: { old1: '舊分類' } })
    const sel = field(m, '要封存的分類')!.find('select')
    expect((sel.element as HTMLSelectElement).value).toBe('old1')
    expect(sel.find('option:checked').text()).toBe('舊分類')
  })

  it('欄位錯誤顯示在該欄位下方', async () => {
    const m = await mountFields(
      { ops: [{ op: 'category_create', ref: 'a', kind: 'budget', name: '旅遊' }] },
      0,
      { errors: { name: '名稱重複' } },
    )
    expect(field(m, '名稱')!.find('.err').text()).toBe('名稱重複')
  })

  it('未變動：送出內容為 null', async () => {
    const m = await mountFields({ ops: [{ op: 'category_create', ref: 'x', kind: 'budget', name: '海外', parent_id: null }] })
    expect(result(m)).toBeNull()
  })

  it('停用：欄位都停用', async () => {
    const m = await mountFields({ ops: [{ op: 'category_rename', id: 'cat1', name: '吃飯' }] }, 0, { disabled: true })
    expect(field(m, '名稱')!.find('input').attributes('disabled')).toBeDefined()
  })

  it('錯誤鍵依目前顯示的欄位：隱藏的欄位不列', async () => {
    const m = await mountFields(
      { ops: [{ op: 'category_create', ref: 'x', kind: 'budget', name: '海外', currency: 'USD' }] },
      0,
      { errors: { currency: '幣別不正確' } },
    )
    expect(field(m, '幣別')!.find('.err').text()).toBe('幣別不正確')
    expect(errorKeys(m)).toContain('currency')
    await field(m, '上層分類')!.find('select').setValue('bud1')
    expect(errorKeys(m)).not.toContain('currency')
    await field(m, '種類')!.find('select').setValue('tag')
    expect(errorKeys(m)).not.toContain('parent_id')
    expect(errorKeys(m)).not.toContain('nature')
  })

  it('原本沒有幣別且仍為 TWD：改名稱後仍不帶 currency；改成 USD 才帶', async () => {
    const m = await mountFields({ ops: [{ op: 'category_create', ref: 'y', kind: 'budget', name: '海外' }] })
    await field(m, '名稱')!.find('input').setValue('出國')
    expect(result(m)).toEqual({ op: 'category_create', ref: 'y', kind: 'budget', name: '出國' })
    const m2 = await mountFields({ ops: [{ op: 'category_create', ref: 'y', kind: 'budget', name: '海外', currency: 'USD' }] })
    await field(m2, '幣別')!.find('select').setValue('TWD')
    expect(result(m2)).toEqual({ op: 'category_create', ref: 'y', kind: 'budget', name: '海外', currency: 'TWD' })
  })

  it('必填欄位留空時不帶該欄位', async () => {
    const m = await mountFields({ ops: [{ op: 'category_rename', id: 'cat1', name: '吃飯' }] })
    await field(m, '名稱')!.find('input').setValue('  ')
    expect(result(m)).toEqual({ op: 'category_rename', id: 'cat1' })
    const m2 = await mountFields({
      ops: [{ op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'bud1', effective_from: '2026-12-01' }],
    })
    await field(m2, '生效日')!.find('input').setValue('')
    expect(result(m2)).toEqual({ op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'bud1' })
    const m3 = await mountFields({ ops: [{ op: 'category_create', ref: 'z', kind: 'expense', name: '寵物' }] })
    await field(m3, '名稱')!.find('input').setValue('')
    expect(result(m3)).toEqual({ op: 'category_create', ref: 'z', kind: 'expense' })
  })
})

describe('SettingsOpFields 食品', () => {
  const nut = { energy: '100', protein: '5', fat: '1', saturated_fat: '0', trans_fat: '0', carbohydrate: '20', sugar: '1', sodium: '50', fiber: '1' }
  const food = (over: Record<string, unknown> = {}) => ({
    kind: 'food', name: '豆漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: nut,
    source: 'web', looked_up_at: '2026-11-29T00:00:00Z', units: [], ...over,
  })

  it('food_update（重新查詢）改蛋白質：去掉 from_lookup、蛋白質為新值', async () => {
    const m = await mountFields({ ops: [{ op: 'food_update', id: 'f1', from_lookup: true, food: food() }] })
    await m.w.find('input[aria-label="蛋白質"]').setValue('8')
    const op = result(m)!
    expect(op).not.toHaveProperty('from_lookup')
    expect(op.id).toBe('f1')
    expect(op.food!.nutrients!.protein).toBe('8')
    expect(op.food!.looked_up_at).toBe('2026-11-29T00:00:00Z')
  })

  it('food_create 未變動：送出內容為 null', async () => {
    const m = await mountFields({ ops: [{ op: 'food_create', ref: 'a', food: food() }] })
    expect(result(m)).toBeNull()
  })

  it('food_create 修改後來源改為 user', async () => {
    const m = await mountFields({ ops: [{ op: 'food_create', ref: 'a', food: food() }] })
    await field(m, '名稱')!.find('input').setValue('無糖豆漿')
    expect(result(m)).toMatchObject({ op: 'food_create', ref: 'a', food: { name: '無糖豆漿', source: 'user' } })
  })

  it('組合引用前面 food_create 的 ref:醬：食材列顯示「醬」，未修改時沒有變動', async () => {
    const m = await mountFields(
      {
        ops: [
          { op: 'food_create', ref: '醬', food: food({ name: '醬', base_unit: 'g' }) },
          { op: 'food_create', ref: '麵', food: food({ kind: 'recipe', name: '拌麵', ingredients: [{ food_id: 'ref:醬', quantity: '10', unit: 'g' }] }) },
        ],
      },
      1,
    )
    expect(m.w.find('.fe-ing-name').text()).toBe('醬')
    // 組合的營養素由食材加總：草稿帶非 0 營養素、未修改時仍視為沒有變動
    expect(result(m)).toBeNull()
  })

  it('food.kind 為 dish：種類選中「食品」', async () => {
    const m = await mountFields({ ops: [{ op: 'food_create', ref: 'a', food: food({ kind: 'dish' }) }] })
    expect(field(m, '種類')!.find('option:checked').text()).toBe('食品')
  })

  it('食品欄位的錯誤顯示在欄位下方；不在表單上的欄位不列入錯誤鍵', async () => {
    const payload: SettingsPayload = { ops: [{ op: 'food_create', ref: 'a', food: food() }] }
    const m = await mountFields(payload, 0, { errors: { name: '名稱必填' } })
    expect(field(m, '名稱')!.find('.err').text()).toBe('名稱必填')
    const m2 = await mountFields(payload, 0, { errors: { 'nutrients.fat': '營養素不可為負數' } })
    const fat = m2.w.findAll('.fe-nut').find((r) => r.find('input[aria-label="脂肪"]').exists())!
    expect(fat.find('[role="alert"]').text()).toBe('營養素不可為負數')
    expect(m2.w.findAll('[role="alert"]')).toHaveLength(1)
    const m3 = await mountFields(payload, 0, { errors: { source: '來源不正確' } })
    expect(m3.w.findAll('[role="alert"]')).toHaveLength(0)
    expect(errorKeys(m3)).not.toContain('source')
  })

  describe('與原值比對', () => {
    const restoreBtn = (m: Mounted, label: string) => field(m, label)!.find('button.restore')

    it('營養門檻：與原本上下限不同的欄位黃底，還原後送出原值', async () => {
      const m = await mountFields({
        ops: [{ op: 'nutrient_target_set', nutrient: 'sodium', min: '100', max: '2000' }],
        before: { '0': { min: null, max: '2400' } },
      })
      expect(field(m, '上限')!.classes()).toContain('changed')
      expect(field(m, '上限')!.find('.orig').text()).toContain('原本：2,400 mg')
      expect(field(m, '下限')!.find('.orig').text()).toContain('原本：無')
      await restoreBtn(m, '上限').trigger('click')
      expect(field(m, '上限')!.classes()).not.toContain('changed')
      expect((field(m, '上限')!.find('input').element as HTMLInputElement).value).toBe('2400')
      expect(result(m)).toEqual({ op: 'nutrient_target_set', nutrient: 'sodium', min: '100', max: '2400' })
    })

    it('營養門檻：值與原值相同（格式不同）時不標示', async () => {
      const m = await mountFields({
        ops: [{ op: 'nutrient_target_set', nutrient: 'sodium', max: '2400' }],
        before: { '0': { min: null, max: '2400.0000' } },
      })
      expect(field(m, '上限')!.classes()).not.toContain('changed')
      expect(field(m, '下限')!.classes()).not.toContain('changed')
    })

    it('分類改名：原值為目前名稱', async () => {
      const m = await mountFields({ ops: [{ op: 'category_rename', id: 'cat1', name: '吃飯' }], names: { cat1: '餐飲' } })
      expect(field(m, '名稱')!.find('.orig').text()).toContain('原本：餐飲')
      await field(m, '名稱')!.find('input').setValue('餐飲')
      expect(field(m, '名稱')!.classes()).not.toContain('changed')
    })

    it('預算規則：原本的扣款預算以名稱顯示，沒有原值時不標示', async () => {
      const ops = [{ op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'bud1', effective_from: '2026-12-01' }]
      const m = await mountFields({ ops, before: { '0': { budget_id: 'bud2' } } })
      expect(field(m, '預算')!.find('.orig').text()).toContain('原本：美股')
      await restoreBtn(m, '預算').trigger('click')
      expect((field(m, '預算')!.find('select').element as HTMLSelectElement).value).toBe('bud2')
      const m2 = await mountFields({ ops })
      expect(field(m2, '預算')!.classes()).not.toContain('changed')
    })

    it('停用時「還原」停用', async () => {
      const m = await mountFields(
        { ops: [{ op: 'nutrient_target_set', nutrient: 'sodium', max: '2000' }], before: { '0': { min: null, max: '2400' } } },
        0,
        { disabled: true },
      )
      expect(restoreBtn(m, '上限').attributes('disabled')).toBeDefined()
    })
  })

  describe('食品 op', () => {
    const cur = (id: string, over: Record<string, unknown> = {}) => ({
      ...food(), id, owner: 'me', aliases: '', category: '', description: '', status: 'active', ingredients: [], name: '舊豆漿', ...over,
    })

    it('修改食品：原值為目前食品，與原值不同的欄位可還原後送出', async () => {
      route({ '/v1/diet/foods/fu1': () => cur('fu1') })
      const m = await mountFields({ ops: [{ op: 'food_update', id: 'fu1', food: { ...food(), name: '新豆漿' } }] })
      expect(field(m, '名稱')!.classes()).toContain('changed')
      expect(field(m, '名稱')!.find('.orig').text()).toContain('原本：舊豆漿')
      await field(m, '名稱')!.find('button.restore').trigger('click')
      expect(field(m, '名稱')!.classes()).not.toContain('changed')
      expect(result(m)!.food!.name).toBe('舊豆漿')
    })

    it('修改食品：目前食品讀取中顯示「…」，讀取失敗顯示「（無法讀取）」', async () => {
      route({ '/v1/diet/foods/fu2': () => new Promise(() => {}) })
      const m = await mountFields({ ops: [{ op: 'food_update', id: 'fu2', food: { ...food(), name: '新' } }] })
      expect(m.w.find('.food-orig').text()).toBe('原本：…')
      expect(m.w.find('.ff.changed').exists()).toBe(false)
      route({ '/v1/diet/foods/fu3': () => Promise.reject(new ApiError(500, 'internal', '壞了')) })
      const m2 = await mountFields({ ops: [{ op: 'food_update', id: 'fu3', food: { ...food(), name: '新' } }] })
      expect(m2.w.find('.food-orig').text()).toBe('原本：（無法讀取）')
    })

    it('新增食品沒有原值', async () => {
      const m = await mountFields({ ops: [{ op: 'food_create', ref: 'a', food: food() }] })
      expect(m.w.find('.ff.changed').exists()).toBe(false)
      expect(m.w.find('.food-orig').exists()).toBe(false)
    })

    it('食材選擇面板開著時修改其他欄位，面板不關閉', async () => {
      const ing = (id: string, name: string) => ({ ...food(), id, name, base_unit: 'g', owner: 'me', aliases: '', category: '', description: '', status: 'active', ingredients: [] })
      route({ '/v1/diet/foods/pi1': () => ing('pi1', '米'), '/v1/diet/foods/pi2': () => ing('pi2', '豆') })
      const m = await mountFields({
        ops: [{
          op: 'food_create', ref: 'r', food: food({
            kind: 'recipe', name: '飯糰', base_amount: '1', base_unit: '份', units: [{ name: '個', amount: '1' }],
            ingredients: [{ food_id: 'pi1', quantity: '100', unit: 'g' }, { food_id: 'pi2', quantity: '20', unit: 'g' }],
          }),
        }],
      })
      const panelOpen = () => m.w.find('input[type="search"]').exists()
      await m.w.findAll('[data-testid="ing-replace"]')[0].trigger('click')
      expect(panelOpen()).toBe(true)
      await field(m, '名稱')!.find('input').setValue('大飯糰')
      expect(panelOpen()).toBe(true)
      await m.w.find('input[aria-label="換算單位 1 數量"]').setValue('2')
      expect(panelOpen()).toBe(true)
      await m.w.findAll('[data-testid="ing-qty"]')[1].setValue('30')
      expect(panelOpen()).toBe(true)
    })
  })
})
