import { describe, expect, it, vi } from 'vitest'
import type { Food, MealComponent } from './diet'
import type { DietEntry } from './events'
import {
  blankMealForm,
  buildMealSet,
  draftEntryFromForm,
  mealFormValue,
  newEntryFromForm,
  toComponents,
  toNutrients,
  newFoodOptions,
  refFood,
  scaleComponents,
  unrefFood,
  validateMealForm,
  withAmount,
  type MealFormValue,
} from './mealForm'

const nut = (energy: string) => ({
  energy, protein: '10', fat: '5', saturated_fat: '1', trans_fat: '0', carbohydrate: '40', sugar: '3', sodium: '200', fiber: '2',
})
const entry = (over: Partial<DietEntry> = {}): DietEntry => ({
  id: 'm1', eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name: '牛肉麵', food_id: 'f1', food_name: '牛肉麵',
  quantity: '1', unit: '碗', nutrients: nut('650'), source: 'food', note: '', ...over,
})
const food = (over: Partial<Food> = {}): Food => ({
  id: 'f2', kind: 'food', owner: 'me', name: '無糖豆漿', aliases: '', category: '', description: '', brand: '統一',
  base_amount: '100', base_unit: 'ml', nutrients: nut('35'), source: 'user', looked_up_at: null,
  status: 'active', units: [{ name: '瓶', amount: '400' }], ingredients: [], ...over,
})
const cnut = (energy: string, protein = '1') => ({
  energy, protein, fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
})
const comps = (): MealComponent[] => [
  { id: 'c1', name: '高麗菜', food_id: 't1', food_name: '高麗菜', owner: 'tfda', quantity: '150', unit: 'g', nutrients: cnut('34.5', '1.5'), source: 'tfda' },
  { id: 'c2', name: '沙拉油', food_id: null, food_name: null, owner: null, quantity: '10', unit: 'g', nutrients: cnut('88.4', '0'), source: 'estimate' },
]
const dish = (over: Partial<DietEntry> = {}): DietEntry =>
  entry({ name: '炒高麗菜', food_id: null, food_name: null, quantity: '1', unit: '盤', nutrients: cnut('122.9', '1.5'), source: 'breakdown', components: comps(), ...over })

// 已確認紀錄的修改：base 與 init 相同
const posted = (e: DietEntry, edit: (v: MealFormValue) => MealFormValue) => buildMealSet(edit(mealFormValue(e)), e, e)

describe('mealFormValue', () => {
  it('引用食品、新食品與沒有引用', () => {
    // 紀錄沒附 food_owner 時來源未知
    expect(mealFormValue(entry()).food).toEqual({ id: 'f1', ref: null, name: '牛肉麵', owner: null })
    expect(mealFormValue(entry({ food_id: null, food_ref: 'ref:n', food_name: '自製豆漿' })).food).toEqual({
      id: null, ref: 'n', name: '自製豆漿', owner: 'new',
    })
    expect(mealFormValue(entry({ food_id: null })).food).toBeNull()
    expect(mealFormValue(entry({ food_owner: 'tfda' })).food?.owner).toBe('tfda')
  })
  it('台北本地時間、空值轉空字串、沒有明細為 null', () => {
    const v = mealFormValue(entry({ meal_tag: null, quantity: null, unit: null, note: null }))
    expect(v).toMatchObject({ eaten_at: '2026-11-26T12:30', meal_tag: '', quantity: '', unit: '', note: '', components: null, custom: false })
    expect(mealFormValue(dish()).components).toHaveLength(2)
  })
})

describe('buildMealSet', () => {
  it('只放有變動的欄位', () => {
    expect(posted(entry(), (v) => ({ ...v, name: '雞肉麵' }))).toEqual({ name: '雞肉麵' })
    expect(posted(entry(), (v) => v)).toEqual({})
  })

  it('有明細：明細改變時送出整份明細（含 id），不帶 nutrients', () => {
    const set = posted(dish(), (v) => ({ ...v, components: [{ ...v.components![0], quantity: '300', nutrients: cnut('69', '3') }, v.components![1]] }))
    expect(set.nutrients).toBeUndefined()
    expect(set.components).toEqual([
      { id: 'c1', name: '高麗菜', food_id: 't1', quantity: '300', unit: 'g', nutrients: cnut('69', '3'), source: 'tfda' },
      { id: 'c2', name: '沙拉油', food_id: null, quantity: '10', unit: 'g', nutrients: cnut('88.4', '0'), source: 'estimate' },
    ])
  })

  it('有明細：份量加倍時明細一起換算，改回原值不送 components', () => {
    const e = dish()
    const v = mealFormValue(e)
    const doubled = { ...v, quantity: '2', components: scaleComponents(v.components!, '2', '1') }
    const set = buildMealSet(doubled, e, e)
    expect(set.quantity).toBe('2')
    expect((set.components as MealComponent[]).map((c) => c.quantity)).toEqual(['300', '20'])
    expect((set.components as MealComponent[])[1].nutrients.energy).toBe('176.8')
    expect(buildMealSet({ ...v, name: '清炒高麗菜' }, e, e)).toEqual({ name: '清炒高麗菜' })
  })

  describe('修改提案', () => {
    const cur = () => entry({ food_id: null, food_name: null, source: 'user' })
    const amend = (preview: Partial<DietEntry>, edit: (v: MealFormValue) => MealFormValue, orig?: Record<string, unknown>, current = cur()) => {
      const init = { ...current, ...preview }
      return buildMealSet(edit(mealFormValue(init)), current, init, orig)
    }

    it('set 依 current 計算：preview 已改份量、使用者未動時，set 含 quantity', () => {
      expect(amend({ quantity: '2' }, (v) => ({ ...v, name: '雞肉麵' }))).toEqual({ name: '雞肉麵', quantity: '2' })
    })

    it('份量換算造成的營養差異不算手改', () => {
      expect(amend({ quantity: '2', nutrients: nut('1300') }, (v) => v)).toEqual({ quantity: '2' })
    })

    it('A：沒有食物、原本 set 有 nutrients，只改名稱時 nutrients 仍在 set', () => {
      expect(amend({ nutrients: nut('999') }, (v) => ({ ...v, name: '雞肉麵' }), { nutrients: nut('999') })).toEqual({
        name: '雞肉麵', nutrients: nut('999'),
      })
    })

    it('B：目前引用食物、提案已改成自訂營養：set 含 food_id null 與 nutrients', () => {
      const set = amend({ food_id: null, food_name: null, source: 'user', nutrients: nut('999') }, (v) => ({ ...v, name: '雞肉麵' }), { nutrients: nut('999') }, entry())
      expect(set).toEqual({ name: '雞肉麵', food_id: null, nutrients: nut('999') })
    })

    it('C：有明細的目標、原本 set 為 components: [] 加 nutrients：改營養後 set 含 components: []', () => {
      const comp = { id: 'c1', name: '麵', food_id: null, quantity: '1', unit: '份', nutrients: nut('300'), source: 'user' }
      const current = entry({ food_id: null, components: [comp] })
      const set = amend(
        { source: 'user', components: [], nutrients: nut('999') },
        (v) => ({ ...v, nutrients: { ...v.nutrients, energy: '888' } }),
        { components: [], nutrients: nut('999') },
        current,
      )
      expect(set).toMatchObject({ components: [], nutrients: { ...nut('999'), energy: '888' } })
    })

    it('eaten_at 只差在秒：表單沒動時沿用原本 set 的 eaten_at', () => {
      const t = '2026-11-26T12:30:20+08:00'
      expect(amend({ eaten_at: t }, (v) => ({ ...v, name: '雞肉麵' }), { eaten_at: t })).toEqual({ name: '雞肉麵', eaten_at: t })
    })
  })

  it('set.food_id only when ref changed', () => {
    const e = entry()
    const v = mealFormValue(e)
    // 同一個食品：不放 food_id
    expect(buildMealSet(refFood(v, { id: 'f1', ref: null, name: '牛肉麵', owner: 'me' }), e, e)).toEqual({})
    // 換成另一個食品：放 food_id；原單位不在新食品中，數量、單位改為基準量
    const set = buildMealSet(refFood(v, { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, food()), e, e)
    expect(set).toEqual({ food_id: 'f2', quantity: '100', unit: 'ml' })
    // 原本沒有引用、改為引用
    const plain = entry({ food_id: null, food_name: null, unit: '瓶' })
    expect(buildMealSet(refFood(mealFormValue(plain), { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, food()), plain, plain)).toEqual({
      food_id: 'f2',
    })
  })

  it('unref gives food_id null and nutrients', () => {
    const e = entry()
    const v = unrefFood(mealFormValue(e))
    expect(v.custom).toBe(true)
    expect(v.food).toBeNull()
    expect(buildMealSet(v, e, e)).toEqual({ food_id: null, nutrients: nut('650') })
    expect(buildMealSet({ ...v, nutrients: { ...v.nutrients, energy: '700' } }, e, e)).toEqual({ food_id: null, nutrients: nut('700') })
  })

  it('ref on breakdown adds components []', () => {
    const e = dish()
    const v = refFood(mealFormValue(e), { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, food({ units: [{ name: '盤', amount: '300' }] }))
    expect(v.components).toBeNull()
    expect(buildMealSet(v, e, e)).toEqual({ food_id: 'f2', components: [] })
  })

  it('拆解紀錄改引用後再取消引用：set 含 components: [] 與 nutrients', () => {
    const e = dish()
    const v = unrefFood(refFood(mealFormValue(e), { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, food({ units: [{ name: '盤', amount: '300' }] })))
    const set = buildMealSet(v, e, e)
    expect(set.components).toEqual([])
    expect((set.nutrients as { energy: string }).energy).toBe('105')
    expect('food_id' in set).toBe(false)
  })
})

describe('newFoodOptions', () => {
  const nf = (over: Record<string, unknown> = {}) => ({
    ref: 'n', save: true,
    food: { name: '自製豆漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: nut('40'), units: [{ name: '杯', amount: '250' }], ...over },
  })

  it('新食品內容可用於單位判斷與營養換算，與食品資料庫的食品相同', () => {
    const [opt] = newFoodOptions([nf()])
    expect(opt).toMatchObject({ ref: 'n', name: '自製豆漿' })
    const v = refFood(mealFormValue(entry({ food_id: null, quantity: '1', unit: '碗' })), { id: null, ref: 'n', name: '自製豆漿', owner: 'new' }, opt.food)
    // 原單位不在新食品中：改為基準量，營養依新食品換算
    expect(v).toMatchObject({ quantity: '100', unit: 'ml' })
    expect(v.nutrients.energy).toBe('40')
    expect(withAmount(v, { quantity: '2', unit: '杯' }, opt.food).nutrients.energy).toBe('200')
  })

  it('缺基準量、單位或營養時沒有食品內容', () => {
    expect(newFoodOptions([nf({ base_amount: undefined })])[0].food).toBeUndefined()
    expect(newFoodOptions(undefined)).toEqual([])
  })
})

describe('refFood／withAmount', () => {
  it('unit not in food resets to base amount, nutrients computed', () => {
    const v = refFood(mealFormValue(entry({ food_id: null })), { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, food())
    expect(v).toMatchObject({ quantity: '100', unit: 'ml', custom: false })
    expect(v.nutrients.energy).toBe('35')
  })
  it('unit in food keeps amount', () => {
    const v = refFood(mealFormValue(entry({ food_id: null, quantity: '2', unit: '瓶' })), { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, food())
    expect(v).toMatchObject({ quantity: '2', unit: '瓶' })
    expect(v.nutrients.energy).toBe('280')
  })
  it('引用中改份量依食品即時換算；沒有引用時只改份量', () => {
    const f = food()
    const v = refFood(mealFormValue(entry({ food_id: null })), { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, f)
    expect(withAmount(v, { unit: '瓶', quantity: '1' }, f).nutrients.energy).toBe('140')
    expect(withAmount(v, { quantity: 'x' }, f).nutrients.energy).toBe('0')
    const plain = mealFormValue(entry({ food_id: null }))
    expect(withAmount(plain, { quantity: '2' }, f).nutrients.energy).toBe('650')
  })
})

describe('draftEntryFromForm', () => {
  const plain = () => entry({ food_id: null, food_name: null, quantity: '3', unit: '片', source: 'estimate' })

  it('沒有食物的紀錄改份量（單位不變），營養依新舊份量等比例換算', () => {
    const e = plain()
    const d = draftEntryFromForm({ ...mealFormValue(e), quantity: '1' }, e)
    expect(d.quantity).toBe('1')
    expect(d.nutrients.energy).toBe('216.6667')
    expect(d.source).toBe('estimate')
  })

  it('改份量同時改單位，不換算；手動改營養以手動值為準', () => {
    const e = plain()
    expect(draftEntryFromForm({ ...mealFormValue(e), quantity: '2', unit: '盤' }, e).nutrients.energy).toBe('650')
    const d = draftEntryFromForm({ ...mealFormValue(e), quantity: '2', nutrients: { ...e.nutrients, energy: '900' } }, e)
    expect(d.nutrients).toMatchObject({ energy: '900', protein: '10' })
    expect(d.source).toBe('user')
  })

  it('引用送 food_id 或 food_ref，營養由後端換算', () => {
    const e = plain()
    const a = draftEntryFromForm(refFood(mealFormValue(e), { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, food()), e)
    expect(a).toMatchObject({ food_id: 'f2', food_ref: null, quantity: '100', unit: 'ml' })
    const b = draftEntryFromForm(refFood(mealFormValue(e), { id: null, ref: 'n', name: '自製豆漿', owner: 'new' }), e)
    expect(b).toMatchObject({ food_id: null, food_ref: 'ref:n', quantity: '3', unit: '片' })
  })

  it('取消引用：food_id／food_ref 清空、nutrients、source user', () => {
    const e = entry({ food_id: null, food_ref: 'ref:n', food_name: '自製豆漿' })
    const d = draftEntryFromForm(unrefFood(mealFormValue(e)), e)
    expect(d).toMatchObject({ food_id: null, food_ref: null, source: 'user', nutrients: nut('650') })
  })

  it('拆解紀錄改引用：不帶明細', () => {
    const e = dish()
    const d = draftEntryFromForm(refFood(mealFormValue(e), { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, food()), e)
    expect(d.components).toBeUndefined()
    expect(d.food_id).toBe('f2')
  })

  it('有明細：帶明細', () => {
    const e = dish()
    const v = mealFormValue(e)
    const d = draftEntryFromForm({ ...v, components: [{ ...v.components![0], quantity: '300' }, v.components![1]] }, e)
    expect(d.components![0].quantity).toBe('300')
  })
})

describe('validateMealForm', () => {
  it('已確認紀錄的修改不能清空原本有的數量或單位', () => {
    const e = entry()
    const errs = validateMealForm({ ...mealFormValue(e), quantity: '', unit: '' }, 'change', e)
    expect(errs).toEqual({ quantity: '請輸入數量', unit: '請輸入單位' })
    // 草稿：沒有引用時數量、單位可清空；引用食品時必填
    expect(validateMealForm({ ...mealFormValue(e), food: null, quantity: '', unit: '' }, 'draft', e)).toEqual({})
    expect(validateMealForm({ ...mealFormValue(e), quantity: '', unit: '' }, 'draft', e)).toEqual({ quantity: '請輸入數量', unit: '請輸入單位' })
  })
  it('品名、時間必填；新增模式引用時數量、單位必填', () => {
    const v = blankMealForm([])
    expect(validateMealForm({ ...v, eaten_at: '' }, 'new', null)).toEqual({ name: '請輸入品名', eaten_at: '請選擇時間' })
    const ref = refFood({ ...v, name: '豆漿' }, { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, food())
    expect(validateMealForm({ ...ref, quantity: '' }, 'new', null)).toEqual({ quantity: '請輸入數量' })
    expect(validateMealForm({ ...v, name: 'x', quantity: '-1' }, 'new', null)).toEqual({ quantity: '數量必須是正數' })
  })
})

describe('blankMealForm', () => {
  it('blankMealForm copies last time and tag', () => {
    const a = { ...mealFormValue(entry()), eaten_at: '2026-11-26T08:00', meal_tag: 'breakfast' }
    const b = { ...mealFormValue(entry()), eaten_at: '2026-11-26T12:30', meal_tag: 'lunch' }
    const v = blankMealForm([a, b])
    expect(v).toMatchObject({ eaten_at: '2026-11-26T12:30', meal_tag: 'lunch', name: '', quantity: '', unit: '', note: '', food: null, components: null, custom: false })
    expect(Object.values(v.nutrients)).toEqual(Array(9).fill('0'))
  })
  it('沒有其他紀錄時為現在、未指定餐別', () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-11-30T04:30:00Z'))
    try {
      expect(blankMealForm([])).toMatchObject({ eaten_at: '2026-11-30T12:30', meal_tag: '' })
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('toComponents／toNutrients', () => {
  it('空白表單切到明細：明細為空', () => {
    const v = toComponents(blankMealForm([]))
    expect(v.components).toEqual([])
    expect(v.food).toBeNull()
  })
  it('已填營養切到明細：目前內容成為第一項，數量與單位空白時為 1 份', () => {
    const v = toComponents({ ...blankMealForm([]), name: '便當', nutrients: nut('850') })
    expect(v.components).toEqual([
      { name: '便當', food_id: null, food_name: null, owner: null, quantity: '1', unit: '份', nutrients: nut('850'), source: 'user' },
    ])
    expect(v).toMatchObject({ name: '便當', quantity: '', unit: '', custom: false })
  })
  it('品名空白時第一項為未命名', () => {
    expect(toComponents({ ...blankMealForm([]), nutrients: nut('10') }).components![0].name).toBe('未命名')
  })
  it('引用食品切到明細：第一項關聯該食品，紀錄改為不引用', () => {
    const f = food()
    const ref = refFood({ ...blankMealForm([]), name: '豆漿' }, { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, f)
    const v = toComponents(ref, f)
    expect(v.components).toEqual([
      { name: '無糖豆漿', food_id: 'f2', food_name: '無糖豆漿', owner: 'me', quantity: ref.quantity, unit: ref.unit, nutrients: ref.nutrients, source: 'user' },
    ])
    expect(v.food).toBeNull()
  })
  it('引用營養為 0 的食品仍產生第一項', () => {
    const f = food({ nutrients: cnut('0', '0') })
    const ref = refFood(blankMealForm([]), { id: 'f2', ref: null, name: '水', owner: 'me' }, f)
    expect(toComponents(ref, f).components).toHaveLength(1)
  })
  it('引用同草稿的新食品：第一項不關聯', () => {
    const v = toComponents({ ...blankMealForm([]), name: '自製豆漿', quantity: '1', unit: '杯', nutrients: nut('80'), food: { id: null, ref: 'n', name: '自製豆漿', owner: 'new' } })
    expect(v.components![0]).toMatchObject({ name: '自製豆漿', food_id: null, owner: null, source: 'user', nutrients: nut('80') })
  })
  it('切回營養素：營養為明細合計，改為自訂', () => {
    const v = toNutrients(mealFormValue(dish()))
    expect(v.components).toBeNull()
    expect(v.custom).toBe(true)
    expect(v.nutrients.energy).toBe('122.9')
    expect(v.nutrients.protein).toBe('1.5')
  })
  it('已入帳拆解紀錄切回營養素、沒改數字：set 帶 nutrients 與 components: []', () => {
    const set = posted(dish(), toNutrients)
    expect(set.components).toEqual([])
    expect((set.nutrients as Record<string, string>).energy).toBe('122.9')
  })
  it('已入帳一般紀錄切到明細：set 帶 components、不帶 nutrients', () => {
    const e = entry({ food_id: null, food_name: null, source: 'user' })
    const set = posted(e, (v) => toComponents(v))
    expect(set.components).toHaveLength(1)
    expect(set.nutrients).toBeUndefined()
  })
})

describe('明細的儲存規則', () => {
  it('明細為空時不能儲存', () => {
    const v = toComponents({ ...blankMealForm([]), name: '便當' })
    expect(validateMealForm(v, 'new', null)).toEqual({ components: '至少要有一項明細' })
    expect(validateMealForm(v, 'draft', null)).toEqual({ components: '至少要有一項明細' })
  })
  it('手動新增帶明細：送明細，不送營養與來源', () => {
    const v = { ...blankMealForm([]), eaten_at: '2026-12-09T12:00', name: '便當', quantity: '1', unit: '個', components: comps() }
    const e = newEntryFromForm(v)
    expect(e).toMatchObject({ name: '便當', food_id: null, quantity: '1', unit: '個' })
    expect(e.nutrients).toBeUndefined()
    expect(e.source).toBeUndefined()
    expect(e.components).toEqual([
      { name: '高麗菜', food_id: 't1', quantity: '150', unit: 'g', nutrients: cnut('34.5', '1.5'), source: 'tfda' },
      { name: '沙拉油', food_id: null, quantity: '10', unit: 'g', nutrients: cnut('88.4', '0'), source: 'estimate' },
    ])
  })
})

describe('toComponents：引用中的食品', () => {
  const linked = (over: Partial<MealFormValue> = {}): MealFormValue => ({
    ...blankMealForm([]), name: '無糖豆漿', quantity: '1', unit: '瓶', nutrients: nut('140'),
    food: { id: 'f2', ref: null, name: '無糖豆漿', owner: 'me' }, ...over,
  })
  it('食品內容尚未讀到：來源留空，由後端沿用食品的來源', () => {
    expect(toComponents(linked()).components![0].source).toBe('')
  })
  it('有食品內容：份量合法時依食品換算營養', () => {
    const c = toComponents(linked(), food()).components![0]
    expect(c).toMatchObject({ quantity: '1', unit: '瓶', source: 'user' })
    expect(c.nutrients.energy).toBe('140')
  })
  it('有食品內容但數量空白或單位不在食品中：改用食品基準量並換算營養', () => {
    const a = toComponents(linked({ quantity: '' }), food()).components![0]
    expect(a).toMatchObject({ quantity: '100', unit: 'ml' })
    expect(a.nutrients.energy).toBe('35')
    const b = toComponents(linked({ unit: '碗' }), food()).components![0]
    expect(b).toMatchObject({ quantity: '100', unit: 'ml' })
  })
})
