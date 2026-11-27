import { describe, expect, it } from 'vitest'
import { describeDefinition, describeOp, type SettingsPayload } from './settingsOps'

const s: SettingsPayload = {
  ops: [{ op: 'category_create', ref: 'n1', kind: 'expense', name: '外食', parent_id: 'c-food' }],
  names: { 'c-food': '餐飲', c2: '飲食', c3: '咖啡', c4: '飲料', c5: '舊分類', b1: '生活費', m1: '儲蓄率' },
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
  it('指標', () => {
    expect(describeOp({ op: 'metric_create', definition: { kind: 'ratio', name: '儲蓄率' } }, s)).toBe('新增指標「儲蓄率」')
    expect(describeOp({ op: 'metric_update', id: 'm1' }, s)).toBe('修改指標「儲蓄率」')
    expect(describeOp({ op: 'metric_archive', id: 'm1' }, s)).toBe('封存指標「儲蓄率」')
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
    expect(describeOp(fs.ops[1], fs)).toBe('新增食物「肉醬麵」（我的料理：肉醬罐頭 0.5 罐、麵線 1 把）')
  })
  it('food_update／food_archive', () => {
    expect(describeOp({ op: 'food_update', id: 'f1', food: { name: '麵線' } }, fs)).toBe('修改食物「麵線」')
    expect(describeOp({ op: 'food_update', id: 'f1', food: {}, from_lookup: true }, fs)).toBe('修改食物「麵線」（重新查詢）')
    expect(describeOp({ op: 'food_archive', id: 'f1' }, fs)).toBe('封存食物「麵線」')
  })
})

describe('describeDefinition', () => {
  it('分類 ID 以 names 顯示', () => {
    const lines = describeDefinition(
      { kind: 'ratio', numerator: [{ sign: 1, source: 'expense', filter: { category_ids: ['c3'] } }], denominator: [{ sign: 1, source: 'income' }] },
      s,
    )
    expect(lines).toEqual(['分子：＋支出（分類：咖啡）', '分母：＋收入'])
  })

  it('分類與標籤只查 names，帳戶用 accountName；查不到顯示未知', () => {
    const acct = (id: string) => (id === 'a1' ? '現金' : '帳戶')
    const lines = describeDefinition(
      {
        kind: 'ratio',
        numerator: [{ sign: 1, source: 'expense', filter: { category_ids: ['c3', 'zz'], tag_ids: ['yy'] } }],
        denominator: [{ sign: 1, source: 'income', filter: { account_ids: ['a1'] } }],
      },
      s,
      acct,
    )
    expect(lines).toEqual(['分子：＋支出（分類：咖啡、未知分類；標籤：未知標籤）', '分母：＋收入（帳戶：現金）'])
    expect(lines.join('')).not.toContain('帳戶：帳戶')
  })
})
