import { describe, expect, it } from 'vitest'
import { ApiError } from './api'
import type { Category } from './catalog'
import type { SettingsOp, SettingsPayload } from './settingsOps'
import {
  canEditSettings,
  categoryChoices,
  categoryCurrency,
  EDITABLE_OPS,
  markEdited,
  removeOp,
  replaceOp,
  routeError,
  sameFood,
  toFoodInput,
} from './settingsEdit'
import { NUTRIENTS } from './diet'

const payload = (ops: SettingsOp[], extra: Partial<SettingsPayload> = {}): SettingsPayload => ({ ops, ...extra })

describe('canEditSettings', () => {
  it('含 metric_add 時不可修改', () => {
    expect(canEditSettings(payload([{ op: 'category_archive', id: 'a' }, { op: 'metric_add' }]))).toBe(false)
  })
  it('九種 op 皆可修改', () => {
    expect(EDITABLE_OPS).toHaveLength(9)
    expect(canEditSettings(payload(EDITABLE_OPS.map((op) => ({ op }))))).toBe(true)
  })
})

describe('replaceOp / removeOp', () => {
  const ops: SettingsOp[] = [{ op: 'category_archive', id: 'a' }, { op: 'category_archive', id: 'b' }]
  it('replaceOp 不改動原陣列', () => {
    const next = replaceOp(ops, 1, { op: 'category_archive', id: 'c' })
    expect(next[1].id).toBe('c')
    expect(ops[1].id).toBe('b')
  })
  it('removeOp 不改動原陣列', () => {
    const next = removeOp(ops, 0)
    expect(next).toHaveLength(1)
    expect(next[0].id).toBe('b')
    expect(ops).toHaveLength(2)
  })
})

describe('toFoodInput', () => {
  it('packaged 轉為 food 並補預設值', () => {
    const f = toFoodInput({ kind: 'packaged', name: '豆漿' })
    expect(f.kind).toBe('food')
    expect(f.brand).toBe('')
    expect(f.units).toEqual([])
    expect(f.source).toBe('user')
    expect(f.source_urls).toEqual([])
    expect(f.looked_up_at).toBeNull()
    for (const n of NUTRIENTS) expect(f.nutrients[n.key]).toBe('0')
    expect('ingredients' in f).toBe(false)
  })
  it('空白營養素為 0，未修改時 sameFood 為 true', () => {
    const f = toFoodInput({ kind: 'food', name: '豆漿', nutrients: { energy: '', protein: ' ', fat: '3' } })
    expect(f.nutrients.energy).toBe('0')
    expect(f.nutrients.protein).toBe('0')
    expect(f.nutrients.fat).toBe('3')
    // FoodForm 送出時空白營養素補 0
    const submitted = { ...f, nutrients: { ...f.nutrients, energy: '0', protein: '0' } }
    expect(sameFood(f, submitted)).toBe(true)
  })
  it('recipe 的營養素一律為 0（由食材加總）', () => {
    const f = toFoodInput({ kind: 'recipe', name: '湯', nutrients: { energy: '300' }, ingredients: [] })
    for (const n of NUTRIENTS) expect(f.nutrients[n.key]).toBe('0')
  })
  it('recipe 才帶 ingredients', () => {
    const f = toFoodInput({ kind: 'recipe', name: '湯', ingredients: [{ food_id: 'x', quantity: '1', unit: 'g' }] })
    expect(f.kind).toBe('recipe')
    expect(f.ingredients).toHaveLength(1)
  })
})

describe('sameFood', () => {
  it('相同內容為 true，改營養素為 false', () => {
    const x = { kind: 'food', name: '豆漿', nutrients: { energy: '50' } }
    expect(sameFood(toFoodInput(x), toFoodInput(x))).toBe(true)
    const y = toFoodInput(x)
    y.nutrients.energy = '51'
    expect(sameFood(toFoodInput(x), y)).toBe(false)
  })
  it('鍵序不同仍視為相同', () => {
    const a = toFoodInput({ kind: 'food', name: 'a' })
    const b = Object.fromEntries(Object.entries(a).reverse()) as typeof a
    expect(sameFood(a, b)).toBe(true)
  })
})

describe('markEdited', () => {
  it('food_update 移除 from_lookup', () => {
    const op: SettingsOp = { op: 'food_update', id: 'f', from_lookup: true, food: { kind: 'food', name: 'a' } }
    const r = markEdited(op, toFoodInput({ kind: 'food', name: 'b' }))
    expect('from_lookup' in r).toBe(false)
    expect(r.food?.name).toBe('b')
  })
  it('food_create 的 source 改為 user 並保留 source_urls', () => {
    const op: SettingsOp = { op: 'food_create', ref: 'r', food: { kind: 'food', name: 'a', source: 'web' } }
    const food = { ...toFoodInput({ kind: 'food', name: 'a', source: 'web' }), source_urls: ['https://x'] }
    const r = markEdited(op, food)
    expect(r.food?.source).toBe('user')
    expect(r.food?.source_urls).toEqual(['https://x'])
  })
})

describe('routeError', () => {
  const s = payload([
    { op: 'category_archive', id: 'a' },
    { op: 'category_archive', id: 'b' },
    { op: 'food_create', food: { kind: 'food', name: 'x' } },
    { op: 'budget_rule_create', effective_from: '2026-12-01', expense_category_id: 'e', budget_id: 'b' },
  ], { names: { e: '餐飲', b: '生活' } })
  it('ops[i].food.X 取 X', () => {
    expect(routeError(new ApiError(400, 'invalid', '錯', 'ops[2].food.base_amount'), 2, s)).toEqual({
      field: 'base_amount',
      message: '錯',
    })
  })
  it('ops[i].X 取 X', () => {
    expect(routeError(new ApiError(400, 'invalid', '錯', 'ops[2].name'), 2, s).field).toBe('name')
  })
  it('ops[i] 或無 field 只有 message', () => {
    expect(routeError(new ApiError(400, 'invalid', '錯', 'ops[2]'), 2, s)).toEqual({ message: '錯' })
    expect(routeError(new ApiError(400, 'invalid', '錯'), 2, s)).toEqual({ message: '錯' })
  })
  it('指向不存在的項目時只加項次', () => {
    expect(routeError(new ApiError(400, 'invalid', '錯', 'ops[9].name'), 1, s).message).toBe('第 10 項：錯')
  })
  it('其他項的錯誤加上項次與描述', () => {
    const r = routeError(new ApiError(400, 'invalid', '預算不存在', 'ops[3].budget_id'), 1, s)
    expect(r.field).toBeUndefined()
    expect(r.message.startsWith('第 4 項（自 2026-12-01 起「餐飲」從「生活」預算扣款）：')).toBe(true)
    expect(r.message.endsWith('預算不存在')).toBe(true)
  })
  describe('移除一項後的錯誤（項次依送出的陣列）', () => {
    it('移除項之後的項次換回原本編號，描述取原本的項目', () => {
      // 移除第 1 項（index 0）後，送出的 ops[2] 是原本的 ops[3]
      const r = routeError(new ApiError(422, 'invalid', '預算不存在', 'ops[2].budget_id'), 0, s, true)
      expect(r.field).toBeUndefined()
      expect(r.message).toBe('第 4 項（自 2026-12-01 起「餐飲」從「生活」預算扣款）：預算不存在')
    })
    it('與移除項同一個項次時仍是其他項的錯誤', () => {
      const r = routeError(new ApiError(422, 'invalid', '錯', 'ops[2].food.base_amount'), 2, s, true)
      expect(r.field).toBeUndefined()
      expect(r.message).toMatch(/^第 4 項（.+）：錯$/)
    })
    it('移除項之前的項次不變', () => {
      const r = routeError(new ApiError(422, 'invalid', '錯', 'ops[0].id'), 2, s, true)
      expect(r.field).toBeUndefined()
      expect(r.message).toMatch(/^第 1 項（.+）：錯$/)
    })
    it('ops[j] 沒有欄位也標明項次；非 ops 欄位只有 message', () => {
      expect(routeError(new ApiError(422, 'invalid', '錯', 'ops[1]'), 1, s, true).message).toMatch(/^第 3 項（.+）：錯$/)
      expect(routeError(new ApiError(422, 'invalid', '錯'), 1, s, true)).toEqual({ message: '錯' })
    })
  })
})

describe('categoryChoices', () => {
  const cats: Category[] = [
    { id: 'p', kind: 'budget', name: '生活', parent_id: null, status: 'active', merged_into: null, currency: 'TWD' },
    { id: 'c', kind: 'budget', name: '餐費', parent_id: 'p', status: 'active', merged_into: null, currency: 'TWD' },
    { id: 'u', kind: 'budget', name: '美金', parent_id: null, status: 'active', merged_into: null, currency: 'USD' },
    { id: 'o', kind: 'budget', name: '舊', parent_id: null, status: 'archived', merged_into: null },
    { id: 'm', kind: 'budget', name: '併', parent_id: null, status: 'active', merged_into: 'p' },
  ]
  const s = payload([
    { op: 'category_create', kind: 'budget', ref: '旅遊', name: '旅遊' },
    { op: 'category_archive', id: 'p' },
    { op: 'category_archive', id: 'p' },
    { op: 'category_create', kind: 'budget', ref: '後面', name: '後面' },
  ])
  it('不列封存與已合併', () => {
    const v = categoryChoices(cats, s, 1, { kind: 'budget' }).map((c) => c.value)
    expect(v).not.toContain('o')
    expect(v).not.toContain('m')
    expect(categoryChoices(cats, s, 1, { kind: 'budget' }).find((c) => c.value === 'c')?.label).toBe('生活／餐費')
  })
  it('topOnly 排除子分類', () => {
    expect(categoryChoices(cats, s, 1, { kind: 'budget', topOnly: true }).map((c) => c.value)).not.toContain('c')
  })
  it('currency 只留對應幣別', () => {
    const v = categoryChoices(cats, s, 0, { kind: 'budget', currency: 'USD' }).map((c) => c.value)
    expect(v).toEqual(['u'])
  })
  it('列出位置在前的同草稿 category_create，不列後面的', () => {
    const v = categoryChoices(cats, s, 2, { kind: 'budget' })
    expect(v).toContainEqual({ value: 'ref:旅遊', label: '旅遊' })
    expect(v.map((c) => c.value)).not.toContain('ref:後面')
  })
  it('currency 也套用在同草稿新增的分類', () => {
    const s2 = payload([
      { op: 'category_create', kind: 'budget', ref: 'usd', name: '美元預算', currency: 'USD' },
      { op: 'category_create', kind: 'budget', ref: 'sub', name: '子預算', parent_id: 'p' },
      { op: 'category_create', kind: 'budget', ref: 'top', name: '新預算' },
      { op: 'category_archive', id: 'p' },
    ])
    const v = categoryChoices(cats, s2, 3, { kind: 'budget', currency: 'TWD' }).map((c) => c.value)
    expect(v).not.toContain('ref:usd')
    expect(v).toContain('ref:sub')
    expect(v).toContain('ref:top')
  })
  it('excludeId 排除', () => {
    expect(categoryChoices(cats, s, 1, { kind: 'budget', excludeId: 'p' }).map((c) => c.value)).not.toContain('p')
  })
})

describe('categoryCurrency', () => {
  const cats: Category[] = [
    { id: 'u', kind: 'budget', name: '美金', parent_id: null, status: 'active', merged_into: null, currency: 'USD' },
    { id: 'uc', kind: 'budget', name: '美金子', parent_id: 'u', status: 'active', merged_into: null },
    { id: 'n', kind: 'budget', name: '無幣別', parent_id: null, status: 'active', merged_into: null },
    { id: 'e', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null },
  ]
  const s = payload([
    { op: 'category_create', kind: 'budget', ref: 'a', name: 'A', currency: 'USD' },
    { op: 'category_create', kind: 'budget', ref: 'b', name: 'B', parent_id: 'ref:a' },
    { op: 'category_create', kind: 'budget', ref: 'c', name: 'C' },
    { op: 'category_create', kind: 'expense', ref: 'd', name: 'D' },
    { op: 'category_create', kind: 'budget', ref: 'f', name: 'F', parent_id: 'u' },
    { op: 'category_archive', id: 'u' },
  ])
  it('資料庫分類：自己的幣別、沿用上層、預設 TWD；非預算或找不到為 null', () => {
    expect(categoryCurrency(cats, s, 'u', 5)).toBe('USD')
    expect(categoryCurrency(cats, s, 'uc', 5)).toBe('USD')
    expect(categoryCurrency(cats, s, 'n', 5)).toBe('TWD')
    expect(categoryCurrency(cats, s, 'e', 5)).toBeNull()
    expect(categoryCurrency(cats, s, 'zz', 5)).toBeNull()
  })
  it('同草稿新增：自己的幣別、沿用上層、預設 TWD；位置在後的不算', () => {
    expect(categoryCurrency(cats, s, 'ref:a', 5)).toBe('USD')
    expect(categoryCurrency(cats, s, 'ref:b', 5)).toBe('USD')
    expect(categoryCurrency(cats, s, 'ref:c', 5)).toBe('TWD')
    expect(categoryCurrency(cats, s, 'ref:d', 5)).toBeNull()
    expect(categoryCurrency(cats, s, 'ref:f', 5)).toBe('USD')
    expect(categoryCurrency(cats, s, 'ref:c', 1)).toBeNull()
  })
})
