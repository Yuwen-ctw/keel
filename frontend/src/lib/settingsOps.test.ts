import { describe, expect, it } from 'vitest'
import { budgetRuleDiff, describeOp, foodCreateDetail, foodUpdateChanges, foodUpdateDiff, foodUpdateIds, nutrientTargetDiffs, type SettingsOp, type SettingsPayload } from './settingsOps'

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
    expect(describeOp(fs.ops[1], fs)).toBe('新增食物「肉醬麵」（自訂組合：肉醬罐頭 0.5 罐、麵線 1 把）')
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

describe('describeOp 原本值', () => {
  const names = { b1: '生活費', b2: '外食', 'c-food': '餐飲' }
  const at = (op: SettingsOp, before: Record<string, string | null>) => describeOp(op, { ops: [op], names, before: { '0': before } }, 0)
  const rule: SettingsOp = { op: 'budget_rule_create', effective_from: '2026-12-01', expense_category_id: 'c-food', budget_id: 'b2' }
  it('營養門檻只列有變化的一側', () => {
    expect(at({ op: 'nutrient_target_set', nutrient: 'protein', min: '60' }, { min: '50', max: '120' })).toBe(
      '蛋白質門檻：下限 50 g → 下限 60 g、上限 120 g → 無',
    )
    expect(at({ op: 'nutrient_target_set', nutrient: 'protein', min: '60' }, { min: null, max: null })).toBe('蛋白質門檻：無 → 下限 60 g')
  })
  it('營養門檻清除與不變', () => {
    expect(at({ op: 'nutrient_target_set', nutrient: 'protein' }, { min: '50', max: null })).toBe('清除蛋白質門檻（原本下限 50 g）')
    expect(at({ op: 'nutrient_target_set', nutrient: 'protein', min: '60' }, { min: '60.0000', max: null })).toBe('蛋白質門檻：不變（下限 60 g）')
  })
  it('預算規則', () => {
    expect(at(rule, { budget_id: 'b1' })).toBe('自 2026-12-01 起「餐飲」扣款預算：生活費 → 外食')
    expect(at(rule, { budget_id: null })).toBe('自 2026-12-01 起「餐飲」扣款預算：無 → 外食')
    expect(at(rule, { budget_id: 'b2' })).toBe('自 2026-12-01 起「餐飲」扣款預算：外食（不變）')
    // 後端輸出小寫 UUID，op 的 ID 可能是大寫：同一個預算仍視為不變
    const upper: SettingsOp = { ...rule, budget_id: 'B2' }
    expect(describeOp(upper, { ops: [upper], names, before: { '0': { budget_id: 'b2' } } }, 0)).toContain('（不變）')
  })
  it('沒有原本值（舊紀錄或未傳索引）維持原文字', () => {
    expect(describeOp(rule, { ops: [rule], names }, 0)).toBe('自 2026-12-01 起「餐飲」從「外食」預算扣款')
    expect(describeOp(rule, { ops: [rule], names, before: { '0': { budget_id: 'b1' } } })).toBe('自 2026-12-01 起「餐飲」從「外食」預算扣款')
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
    source: 'estimate', looked_up_at: null, units: [{ name: '包', amount: '50' }],
  }
  it('foodCreateDetail 列出基準量、營養素、換算單位與來源', () => {
    const lines = foodCreateDetail(input)
    expect(lines).toContainEqual({ label: '基準量', value: '100 g' })
    expect(lines).toContainEqual({ label: '熱量', value: '350 kcal' })
    expect(lines).toContainEqual({ label: '鈉', value: '0 mg' })
    expect(lines).toContainEqual({ label: '換算單位', value: '1 包 = 50 g' })
    expect(lines).toContainEqual({ label: '來源', value: '模型估算' })
  })
  const current = { ...input, id: 'f1', owner: 'me' as const, aliases: '', category: '', description: '', status: 'active', ingredients: [] }
  const withUser = { ...current, source: 'user' }
  it('foodUpdateDiff 只列有變動的欄位', () => {
    const next = { ...input, nutrients: { ...nutrients, energy: '400' } }
    expect(foodUpdateDiff(withUser, next)).toEqual([{ label: '熱量', value: '350 kcal → 400 kcal' }])
  })
  it('foodUpdateDiff 名稱改變時列出名稱，新增明細不列名稱', () => {
    expect(foodUpdateDiff(withUser, { ...input, name: '新餅乾' })).toEqual([{ label: '名稱', value: `${current.name} → 新餅乾` }])
    expect(foodCreateDetail(input).some((l) => l.label === '名稱')).toBe(false)
  })
  it('foodUpdateDiff 沒有目前值時等同新增', () => {
    expect(foodUpdateDiff(null, input)).toEqual(foodCreateDetail(input))
  })
  it('整筆取代：品牌被清空、換算單位被移除', () => {
    const cur = { ...withUser, brand: '好吃牌' }
    const next = { ...input, source: 'user', units: [] }
    expect(foodUpdateDiff(cur, next)).toEqual([
      { label: '品牌', value: '好吃牌 → —' },
      { label: '換算單位', value: '1 包 = 50 g → —' },
    ])
  })
  it('整筆取代：op.food 沒帶的欄位視為清空，營養素缺值為 0', () => {
    const cur = { ...withUser, brand: '好吃牌' }
    const lines = foodUpdateDiff(cur, { name: '餅乾', base_amount: '100', base_unit: 'g', nutrients: { protein: '5' } })
    expect(lines).toContainEqual({ label: '品牌', value: '好吃牌 → —' })
    expect(lines).toContainEqual({ label: '熱量', value: '350 kcal → 0 kcal' })
    expect(lines).toContainEqual({ label: '蛋白質', value: '0 g → 5 g' })
    expect(lines).toContainEqual({ label: '換算單位', value: '1 包 = 50 g → —' })
  })
  it('來源一律改為自訂食品，重新查詢時保留輸入的來源', () => {
    expect(foodUpdateDiff(current, input)).toEqual([{ label: '來源', value: '模型估算 → 自訂食品' }])
    expect(foodUpdateDiff(current, input, true)).toEqual([])
    expect(foodUpdateDiff(current, { ...input, source: 'label' }, true)).toEqual([{ label: '來源', value: '模型估算 → 營養標示' }])
  })
  const recipe = {
    kind: 'recipe' as const, name: '蛋炒飯', brand: '', base_amount: '1', base_unit: '份',
    source: 'user', ingredients: [{ food_id: 'ref:egg', quantity: '2', unit: '顆' }],
  }
  const foodName = (id: string) => (id === 'ref:egg' ? '雞蛋' : id === 'r1' ? '白飯' : id)
  it('組合在新增明細列出食材與用量，不列營養素', () => {
    const lines = foodCreateDetail(recipe, foodName)
    expect(lines).toContainEqual({ label: '食材', value: '雞蛋 2 顆' })
    expect(lines.some((l) => l.label === '熱量')).toBe(false)
  })
  it('組合食材變動出現在差異', () => {
    const cur = {
      ...withUser, kind: 'recipe' as const, base_amount: '1', base_unit: '份', units: [],
      ingredients: [{ food_id: 'r1', name: '白飯', quantity: '200', unit: 'g' }],
    }
    expect(foodUpdateDiff(cur, recipe, false, foodName)).toContainEqual({ label: '食材', value: '白飯 200 g → 雞蛋 2 顆' })
  })
})

describe('結構化差異', () => {
  it('nutrientTargetDiffs 只列有變的一側，describeOp 的文字由它組成', () => {
    const op: SettingsOp = { op: 'nutrient_target_set', nutrient: 'sodium', min: null, max: '2000' }
    expect(nutrientTargetDiffs(op, { min: null, max: '2400' })).toEqual([{ label: '上限', from: '2,400 mg', to: '2,000 mg' }])
    expect(nutrientTargetDiffs(op, { min: null, max: '2000.0' })).toEqual([])
    expect(describeOp(op, { ops: [op], before: { '0': { min: null, max: '2400' } } }, 0)).toBe('鈉門檻：上限 2,400 mg → 上限 2,000 mg')
  })
  it('budgetRuleDiff 不變為 null，UUID 不分大小寫', () => {
    const op: SettingsOp = { op: 'budget_rule_create', expense_category_id: 'c1', budget_id: 'b1' }
    const nameOf = (id: string | null | undefined) => id ?? ''
    expect(budgetRuleDiff(op, { budget_id: 'B1' }, nameOf)).toBeNull()
    expect(budgetRuleDiff(op, { budget_id: null }, nameOf)).toEqual({ label: '扣款預算', from: '無', to: 'b1' })
  })
  it('budgetRuleDiff 兩邊都沒有扣款預算時不列，只有一邊沒有時顯示「無」', () => {
    const nameOf = (id: string | null | undefined) => id ?? ''
    const none: SettingsOp = { op: 'budget_rule_create', expense_category_id: 'c1', budget_id: '' }
    expect(budgetRuleDiff(none, { budget_id: null }, nameOf)).toBeNull()
    expect(budgetRuleDiff(none, { budget_id: 'b1' }, nameOf)).toEqual({ label: '扣款預算', from: 'b1', to: '無' })
  })
  it('foodUpdateChanges 名稱含 → 時 from／to 不被拆開', () => {
    const food = { kind: 'food' as const, name: '甲 → 乙', brand: '', base_amount: '100', base_unit: 'g', nutrients: {} as never, source: 'user', looked_up_at: null, units: [] }
    const cur = { ...food, id: 'f', owner: 'me', name: '舊', aliases: '', category: '', description: '', status: 'active', ingredients: [], nutrients: Object.fromEntries(['energy', 'protein', 'fat', 'saturated_fat', 'trans_fat', 'carbohydrate', 'sugar', 'sodium', 'fiber'].map((k) => [k, '0'])) } as never
    const d = foodUpdateChanges(cur, { ...food, nutrients: cur['nutrients'] ?? {} } as never)
    expect(d[0]).toEqual({ label: '名稱', from: '舊', to: '甲 → 乙' })
    expect(foodUpdateDiff(cur, { ...food } as never)[0]).toEqual({ label: '名稱', value: '舊 → 甲 → 乙' })
  })
})
