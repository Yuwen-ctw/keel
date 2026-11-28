import { describe, expect, it } from 'vitest'
import { describeOp, foodCreateDetail, foodUpdateDiff, foodUpdateIds, type SettingsOp, type SettingsPayload } from './settingsOps'

const s: SettingsPayload = {
  ops: [{ op: 'category_create', ref: 'n1', kind: 'expense', name: '外食', parent_id: 'c-food' }],
  names: { 'c-food': '餐飲', c2: '飲食', c3: '咖啡', c4: '飲料', c5: '舊分類', b1: '生活費' },
}

describe('describeOp', () => {
  it('category_create 含上層與種類', () => {
    expect(describeOp(s.ops[0], s)).toBe('新增支出分類「外食」（上層：餐飲）')
    for (const [k, t] of [['income', '收入'], ['budget', '預算'], ['tag', '標籤']])
      expect(describeOp({ op: 'category_create', kind: k, name: 'X' }, s)).toBe(`新增${t}分類「X」`)
  })
  it('rename／merge／archive', () => {
    expect(describeOp({ op: 'category_rename', id: 'c-food', name: '飲食' }, s)).toBe('「餐飲」改名為「飲食」')
    expect(describeOp({ op: 'category_merge', id: 'c3', into: 'c4' }, s)).toBe('「咖啡」合併到「飲料」')
    expect(describeOp({ op: 'category_archive', id: 'c5' }, s)).toBe('封存「舊分類」')
  })
  it('ref 以同草稿 category_create 的名稱顯示', () => {
    expect(
      describeOp({ op: 'budget_rule_create', effective_from: '2026-12-01', expense_category_id: 'ref:n1', budget_id: 'b1' }, s),
    ).toBe('自 2026-12-01 起「外食」從「生活費」預算扣款')
  })
  it('已移除的指標操作', () => {
    for (const op of ['metric_create', 'metric_update', 'metric_archive'])
      expect(describeOp({ op, id: 'm1' } as SettingsOp, s)).toBe('指標變更（此功能已移除）')
  })
})

describe('describeOp 飲食', () => {
  const fs: SettingsPayload = {
    ops: [
      { op: 'food_create', ref: 'noodle', food: { kind: 'packaged', name: '麵線' } },
      { op: 'food_create', food: { kind: 'recipe', name: '肉醬麵', ingredients: [{ food_id: 'f-can', quantity: '0.5', unit: '罐' }, { food_id: 'ref:noodle', quantity: '1', unit: '把' }] } },
    ],
    names: { 'f-can': '肉醬罐頭', f1: '麵線' },
  }
  it('nutrient_target_set', () => {
    expect(describeOp({ op: 'nutrient_target_set', nutrient: 'protein', min: '90' }, fs)).toBe('蛋白質門檻：下限 90 g')
    expect(describeOp({ op: 'nutrient_target_set', nutrient: 'energy', max: '2000' }, fs)).toBe('熱量門檻：上限 2,000 kcal')
    expect(describeOp({ op: 'nutrient_target_set', nutrient: 'energy' }, fs)).toBe('清除熱量門檻')
  })
  it('food_create 料理列出食材，ref 解析為同草稿食物名稱', () => {
    expect(describeOp(fs.ops[1], fs)).toBe('新增食物「肉醬麵」（組合：肉醬罐頭 0.5 罐、麵線 1 把）')
  })
  it('food_create 的 packaged 描述為食品', () => {
    expect(describeOp(fs.ops[0], fs)).toBe('新增食物「麵線」（食品）')
  })
  it('food_update／food_archive', () => {
    expect(describeOp({ op: 'food_update', id: 'f1', food: { name: '麵線' } }, fs)).toBe('修改食物「麵線」')
    expect(describeOp({ op: 'food_update', id: 'f1', food: {}, from_lookup: true }, fs)).toBe('修改食物「麵線」（重新查詢）')
    expect(describeOp({ op: 'food_archive', id: 'f1' }, fs)).toBe('封存食物「麵線」')
  })
})

describe('foodUpdateIds', () => {
  it('只取 food_update 的食品 id，去除重複', () => {
    const p: SettingsPayload = {
      ops: [
        { op: 'food_update', id: 'f1' },
        { op: 'food_create', ref: 'n1' },
        { op: 'food_update', id: 'f1' },
        { op: 'food_update', id: 'f2' },
      ],
    }
    expect(foodUpdateIds(p)).toEqual(['f1', 'f2'])
    expect(foodUpdateIds(undefined)).toEqual([])
  })
})

describe('食品明細', () => {
  const nutrients = { energy: '350', protein: '', fat: '', saturated_fat: '', trans_fat: '', carbohydrate: '', sugar: '', sodium: '', fiber: '' }
  const input = {
    kind: 'food' as const, name: '餅乾', brand: '', base_amount: '100', base_unit: 'g', nutrients,
    source: 'estimate', source_urls: [], looked_up_at: null, units: [{ name: '包', amount: '50' }],
  }
  it('foodCreateDetail 列出基準量、營養素、換算單位與來源', () => {
    const lines = foodCreateDetail(input)
    expect(lines).toContainEqual({ label: '基準量', value: '100 g' })
    expect(lines).toContainEqual({ label: '熱量', value: '350 kcal' })
    expect(lines).toContainEqual({ label: '鈉', value: '0 mg' })
    expect(lines).toContainEqual({ label: '換算單位', value: '1 包 = 50 g' })
    expect(lines).toContainEqual({ label: '來源', value: '估算' })
  })
  const current = { ...input, id: 'f1', owner: 'me' as const, aliases: '', category: '', description: '', status: 'active', ingredients: [] }
  it('foodUpdateDiff 只列有變動的欄位', () => {
    const next = { ...input, nutrients: { ...nutrients, energy: '400' } }
    expect(foodUpdateDiff(current, next)).toEqual([{ label: '熱量', value: '350 kcal → 400 kcal' }])
  })
  it('foodUpdateDiff 沒有目前值時等同新增', () => {
    expect(foodUpdateDiff(null, input)).toEqual(foodCreateDetail(input))
  })
})
