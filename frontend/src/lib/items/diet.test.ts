import { describe, expect, it } from 'vitest'
import type { DietEntry } from '../events'
import type { Food, Nutrients } from '../diet'
import { itemDef } from './registry'
import { sourceBadge } from './diet'
import { makeTestCtx } from './testCtx'

const nutrients = (over: Partial<Nutrients> = {}): Nutrients => ({
  energy: '120', protein: '8.5', fat: '3', saturated_fat: '1', trans_fat: '0', carbohydrate: '12', sugar: '2', sodium: '90', fiber: '1', ...over,
})
const entry: DietEntry = {
  eaten_at: '2026-12-08T04:30:00Z', // 台北 12:30
  meal_tag: 'lunch',
  name: '無糖豆漿',
  food_id: null,
  quantity: '300',
  unit: 'ml',
  nutrients: nutrients(),
  source: 'label',
  note: null,
}

describe('meal_entry', () => {
  const def = itemDef('meal_entry')
  it('meal row: 品名 數量 單位, kcal, meta 時間 餐別／蛋白質／來源', () => {
    const r = def.row(entry, makeTestCtx())
    expect(r.label).toBe('飲食')
    expect(r.main).toBe('無糖豆漿 300 ml')
    expect(r.amount?.text).toBe('120 kcal')
    expect(r.meta.map((m) => m.text)).toEqual(['12:30 午餐', '蛋白質 8.5 g', '營養標示'])
  })
  it('row without quantity shows only the name', () => {
    expect(def.row({ ...entry, quantity: null, unit: null }, makeTestCtx()).main).toBe('無糖豆漿')
  })
  it('source badge 引用 name is info', () => {
    const ctx = makeTestCtx({}, { f1: { id: 'f1', name: '光泉豆漿' } as Food })
    expect(sourceBadge({ ...entry, food_id: 'f1', food_name: '無糖豆漿' }, ctx)).toEqual({ text: '引用 無糖豆漿', tone: 'info' })
    expect(sourceBadge({ ...entry, food_id: 'f1' }, ctx)).toEqual({ text: '引用 光泉豆漿', tone: 'info' })
    expect(sourceBadge({ ...entry, food_id: 'f9' }, ctx).text).toBe('引用 …')
    expect(sourceBadge({ ...entry, food_id: 'f8' }, makeTestCtx({}, { f8: null })).text).toBe('引用 （無法讀取）')
  })
  it('source badge for a new food ref', () => {
    expect(sourceBadge({ ...entry, food_ref: 'n1', food_name: '自製滷肉' }, makeTestCtx())).toEqual({
      text: '引用 自製滷肉（新食品）', tone: 'info',
    })
  })
  it('source badge by source', () => {
    const t = (source: string) => sourceBadge({ ...entry, source }, makeTestCtx())
    expect(t('web').text).toBe('網路查詢')
    expect(t('user').text).toBe('自訂')
    expect(t('tfda').text).toBe('衛福部')
    expect(t('breakdown').text).toBe('拆解')
  })
  it('estimate badge is warn', () => {
    expect(sourceBadge({ ...entry, source: 'estimate' }, makeTestCtx())).toEqual({ text: '模型估算', tone: 'warn' })
  })
  it('breakdown fields list components', () => {
    const e: DietEntry = {
      ...entry,
      source: 'breakdown',
      components: [
        { name: '白飯', food_id: null, quantity: '1', unit: '碗', nutrients: nutrients({ energy: '280' }), source: 'estimate' },
        { name: '滷肉', food_id: null, quantity: '50', unit: 'g', nutrients: nutrients({ energy: '150' }), source: 'estimate' },
      ],
    }
    const f = def.fields.find((x) => x.key === 'components')!
    expect(f.show?.(e, makeTestCtx())).toBe(true)
    expect(f.show?.(entry, makeTestCtx())).toBe(false)
    expect(f.text(e, makeTestCtx())).toBe('白飯 1 碗 280 kcal、滷肉 50 g 150 kcal')
  })
  it('fields: quantity, time, nutrients', () => {
    const f = (k: string) => def.fields.find((x) => x.key === k)!
    const ctx = makeTestCtx()
    expect(f('quantity').text(entry, ctx)).toBe('300 ml')
    expect(f('eaten_at').text(entry, ctx)).toBe('2026-12-08 12:30')
    expect(f('meal_tag').text(entry, ctx)).toBe('午餐')
    expect(f('protein').text(entry, ctx)).toBe('8.5 g')
    expect(f('note').text(entry, ctx)).toBe('—')
  })
})

describe('new_food', () => {
  const def = itemDef('new_food')
  const nf = {
    ref: 'n1',
    save: true,
    food: { name: '自製滷肉', brand: '家裡', base_amount: '100', base_unit: 'g', nutrients: nutrients({ energy: '250' }) },
  }
  it('new_food row: 名稱 · 品牌, 每份熱量, meta 每 份量', () => {
    const r = def.row(nf, makeTestCtx())
    expect(r.label).toBe('新食品')
    expect(r.main).toBe('自製滷肉 · 家裡')
    expect(r.amount?.text).toBe('250 kcal')
    expect(r.meta.map((m) => m.text)).toEqual(['每 100 g'])
    expect(r.checked).toBe(true)
  })
  it('save false is unchecked; no brand shows only the name', () => {
    const r = def.row({ ...nf, save: false, food: { ...nf.food, brand: '' } }, makeTestCtx())
    expect(r.checked).toBe(false)
    expect(r.main).toBe('自製滷肉')
  })
  it('fields come from the food detail', () => {
    const f = def.fields.find((x) => x.key === 'base')!
    expect(f.text(nf, makeTestCtx())).toBe('100 g')
  })
})
