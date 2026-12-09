import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import SettingsOpEditor from './SettingsOpEditor.vue'
import SettingsOpFields from './fields/SettingsOpFields.vue'
import { itemDef } from '../lib/items/registry'
import { ApiError } from '../lib/api'
import { resetCatalog } from '../lib/catalog'
import type { SettingsOp, SettingsPayload } from '../lib/settingsOps'

const cat = (id: string, kind: string, name: string, over: Record<string, unknown> = {}) => ({
  id,
  kind,
  name,
  parent_id: null,
  status: 'active',
  merged_into: null,
  ...over,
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

const mountEditor = async (
  payload: SettingsPayload,
  index = 0,
  extra: { busy?: boolean; error?: ApiError | null } = {},
) => {
  const w = mount(SettingsOpEditor, {
    props: { payload, index, busy: extra.busy ?? false, error: extra.error ?? null },
    attachTo: document.body,
  })
  await flushPromises()
  return w
}

type W = Awaited<ReturnType<typeof mountEditor>>
const btn = (w: W, text: string) => w.findAll('button').find((b) => b.text() === text)
const field = (w: W, label: string) => w.findAll('.ff').find((f) => f.find('.lbl').text().startsWith(label))
const saved = (w: W) => w.emitted('save')?.[0]?.[0] as SettingsOp | undefined
const optionValues = (w: W, label: string) =>
  field(w, label)!
    .findAll('option')
    .map((o) => (o.element as HTMLOptionElement).value)

describe('SettingsOpEditor', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    document.body.innerHTML = ''
    route()
  })

  it('改名：送出新名稱', async () => {
    const w = await mountEditor({ ops: [{ op: 'category_rename', id: 'cat1', name: '吃飯' }], names: { cat1: '餐飲' } })
    expect(w.text()).toContain('餐飲')
    await field(w, '名稱')!.find('input').setValue('外食')
    await btn(w, '儲存')!.trigger('click')
    expect(saved(w)).toEqual({ op: 'category_rename', id: 'cat1', name: '外食' })
  })

  it('新增分類規則：標籤無上層、子預算無幣別、頂層預算可選 USD、ref 保留', async () => {
    const w = await mountEditor({ ops: [{ op: 'category_create', ref: 'x', kind: 'expense', name: '寵物' }] })
    expect(field(w, '資金性質')).toBeDefined()
    const kind = () => field(w, '種類')!.find('select')
    await kind().setValue('tag')
    expect(field(w, '上層分類')).toBeUndefined()
    expect(field(w, '資金性質')).toBeUndefined()
    await kind().setValue('budget')
    expect(field(w, '幣別')).toBeDefined()
    await field(w, '上層分類')!.find('select').setValue('bud1')
    expect(field(w, '幣別')).toBeUndefined()
    await btn(w, '儲存')!.trigger('click')
    expect(saved(w)).toEqual({ op: 'category_create', ref: 'x', kind: 'budget', name: '寵物', parent_id: 'bud1' })

    const w2 = await mountEditor({ ops: [{ op: 'category_create', ref: 'y', kind: 'budget', name: '海外' }] })
    expect((field(w2, '幣別')!.find('select').element as HTMLSelectElement).value).toBe('TWD')
    await field(w2, '幣別')!.find('select').setValue('USD')
    await btn(w2, '儲存')!.trigger('click')
    expect(saved(w2)).toEqual({ op: 'category_create', ref: 'y', kind: 'budget', name: '海外', currency: 'USD' })
  })

  it('合併目標過濾：同種類同幣別、改來源清空、目標空白不送出', async () => {
    const w = await mountEditor({
      ops: [{ op: 'category_merge', id: 'bud2', into: 'bud3' }],
      names: { bud2: '美股', bud3: '旅費' },
    })
    expect(optionValues(w, '合併到')).not.toContain('bud1')
    expect(optionValues(w, '合併到')).toContain('bud3')
    expect(optionValues(w, '合併到')).not.toContain('bud2')
    expect(w.findAll('optgroup').map((g) => g.attributes('label'))).toEqual(['支出', '收入', '預算', '標籤'])
    await field(w, '被合併的分類')!.find('select').setValue('cat1')
    expect((field(w, '合併到')!.find('select').element as HTMLSelectElement).value).toBe('')
    expect(optionValues(w, '合併到')).toContain('cat2')
    await btn(w, '儲存')!.trigger('click')
    expect(w.text()).toContain('請選擇合併目標')
    expect(w.emitted('save')).toBeUndefined()
    await field(w, '合併到')!.find('select').setValue('cat2')
    await btn(w, '儲存')!.trigger('click')
    expect(saved(w)).toEqual({ op: 'category_merge', id: 'cat1', into: 'cat2' })
  })

  it('扣款規則選項含同草稿新增的分類', async () => {
    const w = await mountEditor(
      {
        ops: [
          { op: 'category_create', ref: '旅遊', kind: 'budget', name: '旅遊' },
          { op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'bud1', effective_from: '2026-12-01' },
        ],
      },
      1,
    )
    const opt = field(w, '預算')!.findAll('option').find((o) => o.text() === '旅遊')
    expect((opt!.element as HTMLOptionElement).value).toBe('ref:旅遊')
    expect(field(w, '生效日')!.find('input').attributes('type')).toBe('date')
    await field(w, '預算')!.find('select').setValue('ref:旅遊')
    await btn(w, '儲存')!.trigger('click')
    expect(saved(w)).toEqual({
      op: 'budget_rule_create',
      expense_category_id: 'cat1',
      budget_id: 'ref:旅遊',
      effective_from: '2026-12-01',
    })
  })

  it('營養門檻：清空上限後不帶 max', async () => {
    const w = await mountEditor({ ops: [{ op: 'nutrient_target_set', nutrient: 'sodium', min: '100', max: '2000' }] })
    expect(field(w, '上限')!.find('.lbl').text()).toContain('mg')
    expect(field(w, '上限')!.find('input').attributes('inputmode')).toBe('decimal')
    await field(w, '上限')!.find('input').setValue('')
    await btn(w, '儲存')!.trigger('click')
    expect(saved(w)).toEqual({ op: 'nutrient_target_set', nutrient: 'sodium', min: '100' })
  })

  it('封存食品：以只搜尋自己的 FoodPicker 更換', async () => {
    vi.useFakeTimers()
    try {
      const w = await mountEditor({ ops: [{ op: 'food_archive', id: 'food1' }], names: { food1: '吐司' } })
      expect(w.text()).toContain('吐司')
      await btn(w, '更換')!.trigger('click')
      await w.find('input[type="search"]').setValue('燕')
      vi.advanceTimersByTime(250)
      await flushPromises()
      const call = apiMock.mock.calls.find((c) => String(c[1]).startsWith('/v1/diet/foods'))!
      expect(String(call[1])).not.toContain('scope=')
      await w.find('[data-testid="food-pick"]').trigger('click')
      expect(w.text()).toContain('燕麥')
      expect(w.find('input[type="search"]').exists()).toBe(false)
      await btn(w, '儲存')!.trigger('click')
      expect(saved(w)).toEqual({ op: 'food_archive', id: 'food9' })
    } finally {
      vi.useRealTimers()
    }
  })

  it('目前值已封存：select 仍選中，標籤取 names', async () => {
    const w = await mountEditor({ ops: [{ op: 'category_archive', id: 'old1' }], names: { old1: '舊分類' } })
    const sel = field(w, '要封存的分類')!.find('select')
    expect((sel.element as HTMLSelectElement).value).toBe('old1')
    expect(sel.find('option:checked').text()).toBe('舊分類')
  })

  it('移除：只有一項時沒有移除，兩項時需確認', async () => {
    const one = await mountEditor({ ops: [{ op: 'category_archive', id: 'cat1' }] })
    expect(btn(one, '移除這一項')).toBeUndefined()
    const w = await mountEditor({
      ops: [
        { op: 'category_archive', id: 'cat1' },
        { op: 'category_archive', id: 'cat2' },
      ],
    })
    await btn(w, '移除這一項')!.trigger('click')
    expect(w.text()).toContain('移除後無法復原')
    expect(w.emitted('remove')).toBeUndefined()
    await btn(w, '確定移除')!.trigger('click')
    expect(w.emitted('remove')).toHaveLength(1)
  })

  it('錯誤：本項欄位顯示在欄位下方，其他項顯示在上方並標明項次', async () => {
    const payload: SettingsPayload = {
      ops: [
        { op: 'category_create', ref: 'a', kind: 'budget', name: '旅遊' },
        { op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'ref:a', effective_from: '2026-12-01' },
      ],
      names: { cat1: '餐飲' },
    }
    const w = await mountEditor(payload, 0, { error: new ApiError(400, 'invalid', '名稱重複', 'ops[0].name') })
    expect(field(w, '名稱')!.find('.err').text()).toBe('名稱重複')
    const w2 = await mountEditor(payload, 0, { error: new ApiError(400, 'invalid', '必須是預算分類', 'ops[1].budget_id') })
    const top = w2.find('.top-err')
    expect(top.text()).toMatch(/^第 2 項（.+）：必須是預算分類$/)
  })

  it('未變動：按儲存只 emit cancel', async () => {
    const w = await mountEditor({ ops: [{ op: 'category_create', ref: 'x', kind: 'budget', name: '海外', parent_id: null }] })
    await btn(w, '儲存')!.trigger('click')
    expect(w.emitted('cancel')).toHaveLength(1)
    expect(w.emitted('save')).toBeUndefined()
  })

  it('忙碌：儲存、取消、移除皆停用', async () => {
    const w = await mountEditor(
      {
        ops: [
          { op: 'category_archive', id: 'cat1' },
          { op: 'category_archive', id: 'cat2' },
        ],
      },
      0,
      { busy: true },
    )
    for (const t of ['儲存', '取消', '移除這一項']) expect(btn(w, t)!.attributes('disabled')).toBeDefined()
  })

  it('隱藏欄位的錯誤改顯示在上方', async () => {
    const w = await mountEditor(
      { ops: [{ op: 'category_create', ref: 'x', kind: 'budget', name: '海外', currency: 'USD' }] },
      0,
      { error: new ApiError(400, 'invalid', '幣別不正確', 'ops[0].currency') },
    )
    expect(field(w, '幣別')!.find('.err').text()).toBe('幣別不正確')
    expect(w.find('.top-err').exists()).toBe(false)
    await field(w, '上層分類')!.find('select').setValue('bud1')
    expect(w.find('.top-err').text()).toBe('幣別不正確')
    await field(w, '種類')!.find('select').setValue('tag')
    await w.setProps({ error: new ApiError(400, 'invalid', '上層不正確', 'ops[0].parent_id') })
    expect(w.find('.top-err').text()).toBe('上層不正確')
    await w.setProps({ error: new ApiError(400, 'invalid', '性質不正確', 'ops[0].nature') })
    expect(w.find('.top-err').text()).toBe('性質不正確')
  })

  it('原本沒有幣別且仍為 TWD：改名稱後仍不帶 currency；改成 USD 才帶', async () => {
    const w = await mountEditor({ ops: [{ op: 'category_create', ref: 'y', kind: 'budget', name: '海外' }] })
    await field(w, '名稱')!.find('input').setValue('出國')
    await btn(w, '儲存')!.trigger('click')
    expect(saved(w)).toEqual({ op: 'category_create', ref: 'y', kind: 'budget', name: '出國' })
    const w2 = await mountEditor({ ops: [{ op: 'category_create', ref: 'y', kind: 'budget', name: '海外', currency: 'USD' }] })
    await field(w2, '幣別')!.find('select').setValue('TWD')
    await btn(w2, '儲存')!.trigger('click')
    expect(saved(w2)).toEqual({ op: 'category_create', ref: 'y', kind: 'budget', name: '海外', currency: 'TWD' })
  })

  it('必填欄位留空時不帶該欄位', async () => {
    const w = await mountEditor({ ops: [{ op: 'category_rename', id: 'cat1', name: '吃飯' }] })
    await field(w, '名稱')!.find('input').setValue('  ')
    await btn(w, '儲存')!.trigger('click')
    expect(saved(w)).toEqual({ op: 'category_rename', id: 'cat1' })
    const w2 = await mountEditor({
      ops: [{ op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'bud1', effective_from: '2026-12-01' }],
    })
    await field(w2, '生效日')!.find('input').setValue('')
    await btn(w2, '儲存')!.trigger('click')
    expect(saved(w2)).toEqual({ op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'bud1' })
    const w3 = await mountEditor({ ops: [{ op: 'category_create', ref: 'z', kind: 'expense', name: '寵物' }] })
    await field(w3, '名稱')!.find('input').setValue('')
    await btn(w3, '儲存')!.trigger('click')
    expect(saved(w3)).toEqual({ op: 'category_create', ref: 'z', kind: 'expense' })
  })

  it('分類清單讀取失敗：上方顯示錯誤與重試，儲存停用', async () => {
    let fail = true
    route({
      '/v1/categories?kind=tag': () => {
        if (fail) throw new ApiError(500, 'internal', '讀取失敗')
        return { items: [] }
      },
    })
    const w = await mountEditor({ ops: [{ op: 'category_archive', id: 'cat1' }] })
    expect(w.find('.top-err').text()).toContain('讀取失敗')
    expect(btn(w, '儲存')!.attributes('disabled')).toBeDefined()
    fail = false
    await btn(w, '重試')!.trigger('click')
    await flushPromises()
    expect(w.find('.top-err').exists()).toBe(false)
    expect(btn(w, '儲存')!.attributes('disabled')).toBeUndefined()
  })

  it('不需要分類清單的操作不受讀取失敗影響', async () => {
    route({
      '/v1/categories?kind=tag': () => {
        throw new ApiError(500, 'internal', '讀取失敗')
      },
    })
    const w = await mountEditor({ ops: [{ op: 'nutrient_target_set', nutrient: 'sodium', max: '2000' }] })
    expect(w.find('.top-err').exists()).toBe(false)
    expect(btn(w, '儲存')!.attributes('disabled')).toBeUndefined()
  })
})

describe('SettingsOpEditor 食品', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    document.body.innerHTML = ''
    route()
  })
  const nut = { energy: '100', protein: '5', fat: '1', saturated_fat: '0', trans_fat: '0', carbohydrate: '20', sugar: '1', sodium: '50', fiber: '1' }
  const food = (over: Record<string, unknown> = {}) => ({
    kind: 'food', name: '豆漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: nut,
    source: 'web', looked_up_at: '2026-11-29T00:00:00Z', units: [], ...over,
  })

  it('food_update（重新查詢）改蛋白質後儲存：去掉 from_lookup、蛋白質為新值', async () => {
    const w = await mountEditor({ ops: [{ op: 'food_update', id: 'f1', from_lookup: true, food: food() }] })
    await w.find('input[aria-label="蛋白質"]').setValue('8')
    await btn(w, '儲存')!.trigger('click')
    const op = saved(w)!
    expect(op).not.toHaveProperty('from_lookup')
    expect(op.id).toBe('f1')
    expect(op.food!.nutrients!.protein).toBe('8')
    expect(op.food!.looked_up_at).toBe('2026-11-29T00:00:00Z')
  })

  it('food_create 未變動直接儲存：只 emit cancel', async () => {
    const w = await mountEditor({ ops: [{ op: 'food_create', ref: 'a', food: food() }] })
    await btn(w, '儲存')!.trigger('click')
    expect(w.emitted('cancel')).toHaveLength(1)
    expect(w.emitted('save')).toBeUndefined()
  })

  it('food_create 修改後來源改為 user', async () => {
    const w = await mountEditor({ ops: [{ op: 'food_create', ref: 'a', food: food() }] })
    await field(w, '名稱')!.find('input').setValue('無糖豆漿')
    await btn(w, '儲存')!.trigger('click')
    expect(saved(w)).toMatchObject({ op: 'food_create', ref: 'a', food: { name: '無糖豆漿', source: 'user' } })
  })

  it('組合引用前面 food_create 的 ref:醬：食材列顯示「醬」', async () => {
    const w = await mountEditor(
      {
        ops: [
          { op: 'food_create', ref: '醬', food: food({ name: '醬', base_unit: 'g' }) },
          { op: 'food_create', ref: '麵', food: food({ kind: 'recipe', name: '拌麵', ingredients: [{ food_id: 'ref:醬', quantity: '10', unit: 'g' }] }) },
        ],
      },
      1,
    )
    expect(w.find('.fe-ing-name').text()).toBe('醬')
    // 組合的營養素由食材加總：草稿帶非 0 營養素、未修改時仍視為沒有變動
    await btn(w, '儲存')!.trigger('click')
    expect(w.emitted('cancel')).toHaveLength(1)
    expect(w.emitted('save')).toBeUndefined()
  })

  it('food.kind 為 dish：種類選中「食品」', async () => {
    const w = await mountEditor({ ops: [{ op: 'food_create', ref: 'a', food: food({ kind: 'dish' }) }] })
    expect(field(w, '種類')!.find('option:checked').text()).toBe('食品')
  })

  it('取消與移除在食品表單中可用；本項食品欄位錯誤顯示在欄位下方，其他欄位錯誤顯示在上方', async () => {
    const payload: SettingsPayload = {
      ops: [
        { op: 'food_create', ref: 'a', food: food() },
        { op: 'food_archive', id: 'f9' },
      ],
    }
    const w = await mountEditor(payload, 0, { error: new ApiError(422, 'invalid', '名稱必填', 'ops[0].food.name') })
    expect(field(w, '名稱')!.find('.err').text()).toBe('名稱必填')
    await btn(w, '取消')!.trigger('click')
    expect(w.emitted('cancel')).toHaveLength(1)
    await btn(w, '移除這一項')!.trigger('click')
    await btn(w, '確定移除')!.trigger('click')
    expect(w.emitted('remove')).toHaveLength(1)
    const w2 = await mountEditor(payload, 0, { error: new ApiError(422, 'invalid', '營養素不可為負數', 'ops[0].food.nutrients.fat') })
    const fat = w2.findAll('.fe-nut').find((r) => r.find('input[aria-label="脂肪"]').exists())!
    expect(fat.find('[role="alert"]').text()).toBe('營養素不可為負數')
    expect(w2.findAll('[role="alert"]')).toHaveLength(1)
    const w3 = await mountEditor(payload, 0, { error: new ApiError(422, 'invalid', '來源不正確', 'ops[0].food.source') })
    expect(w3.find('[role="alert"]').text()).toBe('來源不正確')
  })

  describe('與原值比對', () => {
    const restoreBtn = (w: W, label: string) => field(w, label)!.find('button.restore')

    it('營養門檻：與原本上下限不同的欄位黃底，還原後送出原值', async () => {
      const w = await mountEditor({
        ops: [{ op: 'nutrient_target_set', nutrient: 'sodium', min: '100', max: '2000' }],
        before: { '0': { min: null, max: '2400' } },
      })
      expect(field(w, '上限')!.classes()).toContain('changed')
      expect(field(w, '上限')!.find('.orig').text()).toContain('原本：2,400 mg')
      expect(field(w, '下限')!.find('.orig').text()).toContain('原本：無')
      await restoreBtn(w, '上限').trigger('click')
      expect(field(w, '上限')!.classes()).not.toContain('changed')
      expect((field(w, '上限')!.find('input').element as HTMLInputElement).value).toBe('2400')
      await btn(w, '儲存')!.trigger('click')
      expect(saved(w)).toEqual({ op: 'nutrient_target_set', nutrient: 'sodium', min: '100', max: '2400' })
    })

    it('營養門檻：值與原值相同（格式不同）時不標示', async () => {
      const w = await mountEditor({
        ops: [{ op: 'nutrient_target_set', nutrient: 'sodium', max: '2400' }],
        before: { '0': { min: null, max: '2400.0000' } },
      })
      expect(field(w, '上限')!.classes()).not.toContain('changed')
      expect(field(w, '下限')!.classes()).not.toContain('changed')
    })

    it('分類改名：原值為目前名稱', async () => {
      const w = await mountEditor({ ops: [{ op: 'category_rename', id: 'cat1', name: '吃飯' }], names: { cat1: '餐飲' } })
      expect(field(w, '名稱')!.find('.orig').text()).toContain('原本：餐飲')
      await field(w, '名稱')!.find('input').setValue('餐飲')
      expect(field(w, '名稱')!.classes()).not.toContain('changed')
    })

    it('預算規則：原本的扣款預算以名稱顯示，沒有原值時不標示', async () => {
      const ops = [{ op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'bud1', effective_from: '2026-12-01' }]
      const w = await mountEditor({ ops, before: { '0': { budget_id: 'bud2' } } })
      expect(field(w, '預算')!.find('.orig').text()).toContain('原本：美股')
      await restoreBtn(w, '預算').trigger('click')
      expect((field(w, '預算')!.find('select').element as HTMLSelectElement).value).toBe('bud2')
      const w2 = await mountEditor({ ops })
      expect(field(w2, '預算')!.classes()).not.toContain('changed')
    })

    it('忙碌時「還原」停用', async () => {
      const w = await mountEditor(
        { ops: [{ op: 'nutrient_target_set', nutrient: 'sodium', max: '2000' }], before: { '0': { min: null, max: '2400' } } },
        0,
        { busy: true },
      )
      expect(restoreBtn(w, '上限').attributes('disabled')).toBeDefined()
    })
  })

  describe('食品 op', () => {
    const cur = (id: string, over: Record<string, unknown> = {}) => ({
      ...food(), id, owner: 'me', aliases: '', category: '', description: '', status: 'active', ingredients: [], name: '舊豆漿', ...over,
    })

    it('registry 的 form 涵蓋九種設定 op', () => {
      for (const op of ['category_create', 'category_rename', 'category_merge', 'category_archive', 'budget_rule_create', 'nutrient_target_set', 'food_create', 'food_update', 'food_archive'])
        expect(itemDef(`op:${op}`).form).toBe(SettingsOpFields)
    })

    it('修改食品：原值為目前食品，與原值不同的欄位可還原後送出', async () => {
      route({ '/v1/diet/foods/fu1': () => cur('fu1') })
      const w = await mountEditor({ ops: [{ op: 'food_update', id: 'fu1', food: { ...food(), name: '新豆漿' } }] })
      expect(field(w, '名稱')!.classes()).toContain('changed')
      expect(field(w, '名稱')!.find('.orig').text()).toContain('原本：舊豆漿')
      await field(w, '名稱')!.find('button.restore').trigger('click')
      expect(field(w, '名稱')!.classes()).not.toContain('changed')
      await btn(w, '儲存')!.trigger('click')
      expect(saved(w)!.food!.name).toBe('舊豆漿')
    })

    it('修改食品：目前食品讀取中顯示「…」，讀取失敗顯示「（無法讀取）」', async () => {
      route({ '/v1/diet/foods/fu2': () => new Promise(() => {}) })
      const w = await mountEditor({ ops: [{ op: 'food_update', id: 'fu2', food: { ...food(), name: '新' } }] })
      expect(w.find('.food-orig').text()).toBe('原本：…')
      expect(w.find('.ff.changed').exists()).toBe(false)
      route({ '/v1/diet/foods/fu3': () => Promise.reject(new ApiError(500, 'internal', '壞了')) })
      const w2 = await mountEditor({ ops: [{ op: 'food_update', id: 'fu3', food: { ...food(), name: '新' } }] })
      expect(w2.find('.food-orig').text()).toBe('原本：（無法讀取）')
    })

    it('新增食品沒有原值', async () => {
      const w = await mountEditor({ ops: [{ op: 'food_create', ref: 'a', food: food() }] })
      expect(w.find('.ff.changed').exists()).toBe(false)
      expect(w.find('.food-orig').exists()).toBe(false)
    })

    it('食材選擇面板開著時修改其他欄位，面板不關閉', async () => {
      const ing = (id: string, name: string) => ({ ...food(), id, name, base_unit: 'g', owner: 'me', aliases: '', category: '', description: '', status: 'active', ingredients: [] })
      route({ '/v1/diet/foods/pi1': () => ing('pi1', '米'), '/v1/diet/foods/pi2': () => ing('pi2', '豆') })
      const w = await mountEditor({
        ops: [{
          op: 'food_create', ref: 'r', food: food({
            kind: 'recipe', name: '飯糰', base_amount: '1', base_unit: '份', units: [{ name: '個', amount: '1' }],
            ingredients: [{ food_id: 'pi1', quantity: '100', unit: 'g' }, { food_id: 'pi2', quantity: '20', unit: 'g' }],
          }),
        }],
      })
      const panelOpen = () => w.find('input[type="search"]').exists()
      await w.findAll('[data-testid="ing-replace"]')[0].trigger('click')
      expect(panelOpen()).toBe(true)
      await field(w, '名稱')!.find('input').setValue('大飯糰')
      expect(panelOpen()).toBe(true)
      await w.find('input[aria-label="換算單位 1 數量"]').setValue('2')
      expect(panelOpen()).toBe(true)
      await w.findAll('[data-testid="ing-qty"]')[1].setValue('30')
      expect(panelOpen()).toBe(true)
    })
  })
})
