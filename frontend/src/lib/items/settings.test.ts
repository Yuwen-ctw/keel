import { describe, expect, it } from 'vitest'
import type { Food } from '../diet'
import type { SettingsOp, SettingsPayload } from '../settingsOps'
import { itemDef } from './registry'
import { settingsItem, settingsOriginal } from './settings'
import { makeTestCtx } from './testCtx'

const settings = (ops: SettingsOp[], over: Partial<SettingsPayload> = {}): SettingsPayload => ({
  ops,
  names: { c1: '午餐', c2: '交通', b1: '餐費', f1: '無糖豆漿' },
  ...over,
})
const rowOf = (p: SettingsPayload, i = 0, ctx = makeTestCtx()) => {
  const item = settingsItem(p, i)
  return itemDef(`op:${p.ops[i].op}`).row(item, ctx)
}
const texts = (m: { text: string }[]) => m.map((x) => x.text)
const nutrients = { energy: '250', protein: '10', fat: '5', saturated_fat: '1', trans_fat: '0', carbohydrate: '30', sugar: '3', sodium: '100', fiber: '2' }

describe('settings ops', () => {
  it('category_create: name, meta 種類／上層', () => {
    const r = rowOf(settings([{ op: 'category_create', kind: 'expense', name: '宵夜', parent_id: 'c1' }]))
    expect(r.label).toBe('新增分類')
    expect(r.main).toBe('宵夜')
    expect(texts(r.meta)).toEqual(['支出分類', '上層 午餐'])
    expect(r.amount).toBeUndefined()
  })
  it('category_create under a new parent ref and budget currency', () => {
    const p = settings([
      { op: 'category_create', ref: 'p', kind: 'expense', name: '新上層' },
      { op: 'category_create', kind: 'budget', name: '美金預算', currency: 'USD', parent_id: 'ref:p' },
    ])
    expect(texts(rowOf(p, 1).meta)).toEqual(['預算分類', '上層 新上層', '幣別 USD'])
  })
  it('category_rename diff uses names', () => {
    const r = rowOf(settings([{ op: 'category_rename', id: 'c1', name: '午餐便當' }]))
    expect(r.label).toBe('分類改名')
    expect(r.main).toBe('午餐便當')
    expect(r.diffs).toEqual([{ label: '名稱', from: '午餐', to: '午餐便當' }])
  })
  it('category_merge and archive have no counts', () => {
    const m = rowOf(settings([{ op: 'category_merge', id: 'c1', into: 'c2' }]))
    expect(m.label).toBe('合併分類')
    expect(m.main).toBe('午餐 → 交通')
    expect(texts(m.meta)).toEqual(['原分類的紀錄改歸到合併後的分類'])
    const a = rowOf(settings([{ op: 'category_archive', id: 'c1' }]))
    expect(a.label).toBe('封存分類')
    expect(a.main).toBe('午餐')
    expect(texts(a.meta)).toEqual(['封存後不能再選，既有紀錄不變'])
    expect(JSON.stringify([m, a])).not.toMatch(/\d+ 筆/)
  })
  it('budget_rule_create: category, budget, 自 日期 起, diff from before', () => {
    const op: SettingsOp = { op: 'budget_rule_create', expense_category_id: 'c1', budget_id: 'b1', effective_from: '2026-12-01' }
    const plain = rowOf(settings([op]))
    expect(plain.label).toBe('預算規則')
    expect(plain.main).toBe('午餐')
    expect(plain.amount?.text).toBe('餐費')
    expect(texts(plain.meta)).toEqual(['自 2026-12-01 起'])
    expect(plain.diffs).toEqual([])
    const changed = rowOf(settings([op], { before: { '0': { budget_id: 'b9' } }, names: { c1: '午餐', b1: '餐費', b9: '交通預算' } }))
    expect(changed.diffs).toEqual([{ label: '扣款預算', from: '交通預算', to: '餐費' }])
    const none = rowOf(settings([op], { before: { '0': { budget_id: null } } }))
    expect(none.diffs).toEqual([{ label: '扣款預算', from: '無', to: '餐費' }])
    const same = rowOf(settings([op], { before: { '0': { budget_id: 'B1' } } }))
    expect(same.diffs).toEqual([])
  })
  it('nutrient_target_set diff 上限 2,400 → 2,000 from payload.before', () => {
    const op: SettingsOp = { op: 'nutrient_target_set', nutrient: 'sodium', min: null, max: '2000' }
    const r = rowOf(settings([op], { before: { '0': { min: null, max: '2400' } } }))
    expect(r.label).toBe('營養門檻')
    expect(r.main).toBe('鈉')
    expect(r.amount?.text).toBe('上限 2,000 mg')
    expect(r.diffs).toEqual([{ label: '上限', from: '2,400 mg', to: '2,000 mg' }])
  })
  it('nutrient_target_set: both sides, new side from 無, cleared, no before', () => {
    const both = rowOf(settings([{ op: 'nutrient_target_set', nutrient: 'protein', min: '60', max: '120' }], { before: { '0': { min: '50', max: '120.0' } } }))
    expect(both.amount?.text).toBe('下限 60 g ・ 上限 120 g')
    expect(both.diffs).toEqual([{ label: '下限', from: '50 g', to: '60 g' }])
    const fresh = rowOf(settings([{ op: 'nutrient_target_set', nutrient: 'protein', min: '60', max: null }], { before: { '0': { min: null, max: null } } }))
    expect(fresh.diffs).toEqual([{ label: '下限', from: '無', to: '60 g' }])
    const cleared = rowOf(settings([{ op: 'nutrient_target_set', nutrient: 'protein', min: null, max: null }], { before: { '0': { min: '60', max: null } } }))
    expect(cleared.amount?.text).toBe('清除門檻')
    expect(cleared.diffs).toEqual([{ label: '下限', from: '60 g', to: '無' }])
    const old = rowOf(settings([{ op: 'nutrient_target_set', nutrient: 'protein', min: '60', max: null }]))
    expect(old.diffs).toEqual([])
  })
  it('food_create: name · brand, kcal; fields list the details', () => {
    const op: SettingsOp = { op: 'food_create', food: { kind: 'food', name: '豆漿', brand: '光泉', base_amount: '100', base_unit: 'ml', nutrients, source: 'user' } }
    const p = settings([op])
    const r = rowOf(p)
    expect(r.label).toBe('新增食品')
    expect(r.main).toBe('豆漿 · 光泉')
    expect(r.amount?.text).toBe('250 kcal')
    const def = itemDef('op:food_create')
    expect(def.fields.find((f) => f.key === 'base')!.text(settingsItem(p, 0), makeTestCtx())).toBe('100 ml')
  })
  it('food_update: diffs from the current food; loading none; failed none', () => {
    const op: SettingsOp = { op: 'food_update', id: 'f1', food: { kind: 'food', name: '無糖豆漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: { ...nutrients, energy: '40' } } }
    const p = settings([op])
    const cur = {
      id: 'f1', kind: 'food', owner: 'me', name: '無糖豆漿', brand: '', base_amount: '100', base_unit: 'ml',
      nutrients: { ...nutrients, energy: '30' }, source: 'user', units: [], ingredients: [],
    } as unknown as Food
    const r = rowOf(p, 0, makeTestCtx({}, { f1: cur }))
    expect(r.label).toBe('修改食品')
    expect(r.main).toBe('無糖豆漿')
    expect(r.amount?.text).toBe('40 kcal')
    expect(r.diffs).toEqual([{ label: '熱量', from: '30 kcal', to: '40 kcal' }])
    expect(rowOf(p, 0, makeTestCtx()).diffs).toEqual([])
    expect(rowOf(p, 0, makeTestCtx({}, { f1: null })).diffs).toEqual([])
    expect(rowOf(p, 0, makeTestCtx()).meta).toEqual([])
    // 新內容沒有名稱時，名稱位置顯示目前食品的讀取狀態
    const unnamed = settings([{ ...op, food: { ...op.food, name: '' } }])
    expect(rowOf(unnamed, 0, makeTestCtx()).main).toBe('…')
    expect(rowOf(unnamed, 0, makeTestCtx({}, { f1: null })).main).toBe('（無法讀取）')
    expect(rowOf(unnamed, 0, makeTestCtx({}, { f1: cur })).main).toBe('無糖豆漿')
    // 已確認時不比對目前食品
    expect(rowOf(p, 0, makeTestCtx({ status: 'confirmed' }, { f1: cur })).diffs).toEqual([])
  })
  it('names containing → stay in one side of the diff', () => {
    const op: SettingsOp = { op: 'food_update', id: 'f1', food: { kind: 'food', name: 'A → B', brand: '', base_amount: '100', base_unit: 'ml', nutrients } }
    const cur = {
      id: 'f1', kind: 'food', owner: 'me', name: '舊 → 名', brand: '', base_amount: '100', base_unit: 'ml',
      nutrients, source: 'user', units: [], ingredients: [],
    } as unknown as Food
    const r = rowOf(settings([op]), 0, makeTestCtx({}, { f1: cur }))
    expect(r.diffs).toEqual([{ label: '名稱', from: '舊 → 名', to: 'A → B' }])
  })
  it('unregistered op uses a generic row and never throws', () => {
    const p = settings([{ op: 'metric_set' }])
    const def = itemDef('op:metric_set')
    const r = def.row(settingsItem(p, 0), makeTestCtx())
    expect(r.main).toBe('指標變更（此功能已移除）')
    expect(r.amount).toBeUndefined()
    expect(r.diffs).toEqual([])
    expect(def.fields).toEqual([])
    expect(itemDef('op:whatever').row(settingsItem(settings([{ op: 'whatever' }]), 0), makeTestCtx()).main).toBe('whatever')
  })
  it('food_archive: name from names', () => {
    const r = rowOf(settings([{ op: 'food_archive', id: 'f1' }]))
    expect(r.label).toBe('封存食品')
    expect(r.main).toBe('無糖豆漿')
    expect(r.amount).toBeUndefined()
  })
})

describe('settings op 欄位與原值', () => {
  const fieldText = (p: SettingsPayload, key: string, ctx = makeTestCtx()) =>
    itemDef(`op:${p.ops[0].op}`).fields.find((f) => f.key === key)!.text(settingsItem(p, 0), ctx)

  it('營養門檻：原值取自 before，欄位文字為「數值 單位」或「無」', () => {
    const p = settings([{ op: 'nutrient_target_set', nutrient: 'sodium', max: '2000' }], { before: { '0': { min: null, max: '2400' } } })
    expect(settingsOriginal(settingsItem(p, 0))).toEqual({ min: null, max: '2400' })
    expect(fieldText(p, 'max')).toBe('2,000 mg')
    expect(fieldText(p, 'min')).toBe('無')
  })
  it('分類改名：原值為名稱對照中的目前名稱；對照沒有時沒有原值', () => {
    expect(settingsOriginal(settingsItem(settings([{ op: 'category_rename', id: 'c1', name: '吃' }]), 0))).toEqual({ name: '午餐' })
    expect(settingsOriginal(settingsItem(settings([{ op: 'category_rename', id: 'zz', name: '吃' }]), 0))).toBeUndefined()
  })
  it('預算規則：原本有扣款預算才有原值；名稱優先用目錄的「上層／子分類」', () => {
    const op = { op: 'budget_rule_create', expense_category_id: 'c1', budget_id: 'b1', effective_from: '2026-12-01' }
    expect(settingsOriginal(settingsItem(settings([op], { before: { '0': { budget_id: 'b9' } } }), 0))).toEqual({ budget_id: 'b9' })
    expect(settingsOriginal(settingsItem(settings([op], { before: { '0': { budget_id: null } } }), 0))).toBeUndefined()
    expect(fieldText(settings([op]), 'expense_category_id')).toBe('生活／吃')
    expect(fieldText(settings([op]), 'budget_id')).toBe('餐費')
  })
  it('分類名稱：目錄與名稱對照都沒有時依目錄狀態顯示，不出現 UUID', () => {
    const op = { op: 'budget_rule_create', expense_category_id: 'x9', budget_id: 'b1' }
    expect(fieldText(settings([op]), 'expense_category_id', makeTestCtx({ expenseCats: null }))).toBe('…')
    expect(fieldText(settings([op]), 'expense_category_id', makeTestCtx({ expenseCats: 'failed' }))).toBe('（無法讀取）')
    expect(fieldText(settings([op]), 'expense_category_id')).toBe('（未知）')
  })
  it('合併分類：沒有合併目標時驗證失敗', () => {
    const def = itemDef('op:category_merge')
    expect(def.validate!(settingsItem(settings([{ op: 'category_merge', id: 'c1' }]), 0), makeTestCtx())).toEqual({ into: '請選擇合併目標' })
    expect(def.validate!(settingsItem(settings([{ op: 'category_merge', id: 'c1', into: 'c2' }]), 0), makeTestCtx())).toEqual({})
  })
})

describe('食品 op 的食材名稱', () => {
  it('同草稿新增的食材（ref:）用草稿上的名稱，已有食品查食品快取', () => {
    const p = settings([
      { op: 'food_create', ref: 'a', food: { kind: 'food', name: '豆漿', base_amount: '100', base_unit: 'ml', nutrients, units: [] } },
      {
        op: 'food_create',
        ref: 'b',
        food: {
          kind: 'recipe', name: '早餐', base_amount: '1', base_unit: '份', nutrients, units: [],
          ingredients: [{ food_id: 'ref:a', quantity: '100', unit: 'ml' }, { food_id: 'f7', quantity: '1', unit: '個' }],
        },
      },
    ] as SettingsOp[])
    const ctx = makeTestCtx({}, { f7: { id: 'f7', name: '饅頭' } as Food })
    const item = settingsItem(p, 1)
    const f = itemDef('op:food_create').fields.find((x) => x.key === 'ingredients')!
    const text = f.text(item, ctx)
    expect(text).toContain('豆漿')
    expect(text).toContain('饅頭')
    expect(text).not.toContain('…')
  })
})
