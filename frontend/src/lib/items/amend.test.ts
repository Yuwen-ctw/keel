import { describe, expect, it } from 'vitest'
import type { Amendment } from '../amendmentEdit'
import type { DietAmendment } from '../events'
import type { Nutrients } from '../diet'
import { amendRow, financeAmendView, mealAmendView, AMEND_TARGET_KIND } from './amend'
import { makeTestCtx } from './testCtx'

const ctx = makeTestCtx()
const texts = (m: { text: string }[]) => m.map((x) => x.text)
const currentExpense = {
  amount: '120', currency: 'TWD', merchant: '八方雲集', item: '鍋貼', note: '', category_id: 'c1', tag_ids: ['t1'],
  budget_override_id: null, occurred_on: '2026-12-05',
}
const expenseAmend = (over: Partial<Amendment> = {}): Amendment => ({
  target: 'expense_line', target_id: 'x1', action: 'update', set: { category_id: 'c2' }, current: currentExpense, ...over,
})
const nutrients = (over: Partial<Nutrients> = {}): Nutrients => ({
  energy: '300', protein: '10', fat: '3', saturated_fat: '1', trans_fat: '0', carbohydrate: '40', sugar: '2', sodium: '90', fiber: '1', ...over,
})

describe('finance amendments', () => {
  it('target kinds', () => {
    expect(AMEND_TARGET_KIND.balance_snapshot).toBe('balance')
    expect(AMEND_TARGET_KIND.investment_trade).toBe('trade')
  })
  it('view: prior = current ?? before; occurredOn from prior', () => {
    const v = financeAmendView(expenseAmend())
    expect(v).toMatchObject({ target: 'expense', action: 'update', occurredOn: '2026-12-05', set: { category_id: 'c2' } })
    expect(v.prior).toBe(currentExpense)
    const c = financeAmendView(expenseAmend({ current: undefined, before: { ...currentExpense, amount: '99' } }))
    expect(c.prior?.amount).toBe('99')
    expect(financeAmendView(expenseAmend({ action: 'void' })).action).toBe('void')
  })
  it('update row shows target row after set, label 修改支出, first meta is bold date', () => {
    const r = amendRow(financeAmendView(expenseAmend()), ctx)
    expect(r.label).toBe('修改支出')
    expect(r.main).toBe('八方雲集 · 鍋貼')
    expect(r.amount).toEqual({ text: '120' })
    expect(r.meta[0]).toEqual({ text: '12/05', strong: true })
    expect(texts(r.meta).slice(1)).toEqual(['交通', '#外食'])
    expect(r.diffs).toEqual([{ label: '分類', from: '生活／吃', to: '交通' }])
    expect(r.struck).toBeFalsy()
  })
  it('amount changed puts old value in was, not in diffs', () => {
    const r = amendRow(financeAmendView(expenseAmend({ set: { amount: '150', note: '加點' } })), ctx)
    expect(r.amount).toEqual({ text: '150', was: '120' })
    expect(r.diffs).toEqual([{ label: '備註', from: '—', to: '加點' }])
  })
  it('formatted-equal fields are not listed', () => {
    const r = amendRow(financeAmendView(expenseAmend({ set: { amount: '120.00', note: '', tag_ids: ['t1'] } })), ctx)
    expect(r.amount).toEqual({ text: '120' })
    expect(r.diffs).toEqual([])
  })
  it('void expense row struck, no diffs, label 作廢支出', () => {
    const e = amendRow(financeAmendView(expenseAmend({ action: 'void', set: {} })), ctx)
    expect(e.label).toBe('作廢支出')
    expect(e.struck).toBe(true)
    expect(e.diffs).toEqual([])
    expect(e.main).toBe('八方雲集 · 鍋貼')
  })
  it('void meal row struck, no diffs, label 作廢飲食, time only in the bold date', () => {
    const m = amendRow(
      mealAmendView({
        target_id: 'm1', void: true,
        current: { eaten_at: '2026-12-08T04:30:00Z', name: '豆漿', quantity: '300', unit: 'ml', nutrients: nutrients(), meal_tag: 'lunch' },
      }),
      ctx,
    )
    expect(m.label).toBe('作廢飲食')
    expect(m.struck).toBe(true)
    expect(m.diffs).toEqual([])
    expect(m.main).toBe('豆漿 300 ml')
    expect(m.meta[0]).toEqual({ text: '12/08 12:30', strong: true })
    expect(texts(m.meta)).toEqual(['12/08 12:30', '午餐', '蛋白質 10 g'])
  })
  it('missing prior gives missing row 找不到原紀錄', () => {
    const r = amendRow(financeAmendView(expenseAmend({ current: undefined })), ctx)
    expect(r.missing).toBe(true)
    expect(r.main).toBe('找不到原紀錄')
    expect(r.label).toBe('修改支出')
    expect(r.diffs).toEqual([])
    expect(amendRow(mealAmendView({ target_id: 'm1', set: { name: 'x' } }), ctx).main).toBe('找不到原紀錄')
  })
  it('confirmed uses before', () => {
    const a = expenseAmend({ current: undefined, before: { ...currentExpense, category_id: 'c1' }, set: { category_id: 'c2' } })
    const r = amendRow(financeAmendView(a), makeTestCtx({ status: 'confirmed' }))
    expect(r.diffs).toEqual([{ label: '分類', from: '生活／吃', to: '交通' }])
    expect(r.meta[0].text).toBe('12/05')
  })
  it('balance amendment shows the new balance, not the delta', () => {
    const a: Amendment = {
      target: 'balance_snapshot', target_id: 'b1', action: 'update', set: { amount: '12000' },
      current: { account_id: 'a1', amount: '10000', delta: '500', occurred_on: '2026-12-01' },
    }
    const r = amendRow(financeAmendView(a), ctx)
    expect(r.label).toBe('修改餘額')
    expect(r.amount).toEqual({ text: '12,000', was: '10,000' })
  })
  it('trade amendment: total changes go to was, quantity listed', () => {
    const a: Amendment = {
      target: 'investment_trade', target_id: 't1', action: 'update', set: { quantity: '20' },
      current: { account_id: 'a1', symbol: '2330', quantity: '10', price: '100', fee: '0', tax: '0', note: '', occurred_on: '2026-12-02' },
    }
    const r = amendRow(financeAmendView(a), ctx)
    expect(r.amount).toEqual({ text: '2,000', was: '1,000' })
    expect(r.diffs).toEqual([{ label: '數量', from: '10', to: '20' }])
  })
})

describe('meal amendments', () => {
  const current = {
    eaten_at: '2026-12-08T04:30:00Z', meal_tag: 'lunch', name: '豆漿', quantity: '1', unit: '杯',
    nutrients: nutrients(), note: null, food_id: 'f1', food_name: '無糖豆漿', food_owner: 'me', source: 'user',
  }
  it('view: prior = current ?? before; occurredOn date and time', () => {
    const v = mealAmendView({ target_id: 'm1', set: { quantity: '2' }, current })
    expect(v).toMatchObject({ target: 'meal_entry', action: 'update', occurredOn: '2026-12-08 12:30' })
    expect(mealAmendView({ target_id: 'm1', set: {}, before: current }).prior).toBe(current)
  })
  it('meal amend quantity change: kcal was struck, other nutrients only in fields', () => {
    const a: DietAmendment = {
      target_id: 'm1', set: { quantity: '2' }, current,
      preview: { ...current, quantity: '2', nutrients: nutrients({ energy: '600', protein: '20' }) },
    }
    const r = amendRow(mealAmendView(a), ctx)
    expect(r.label).toBe('修改飲食')
    expect(r.amount).toEqual({ text: '600 kcal', was: '300 kcal' })
    expect(r.diffs).toEqual([{ label: '份量', from: '1 杯', to: '2 杯' }])
    expect(r.meta[0]).toEqual({ text: '12/08 12:30', strong: true })
    expect(texts(r.meta)).toEqual(['12/08 12:30', '午餐', '蛋白質 20 g', '引用 無糖豆漿'])
  })
  it('changing the food reference lists 引用食品', () => {
    const a: DietAmendment = {
      target_id: 'm1', set: { food_id: 'f2' }, current,
      preview: { ...current, food_id: 'f2', source: 'tfda' },
    }
    const r = amendRow(mealAmendView(a), makeTestCtx({}, { f2: { id: 'f2', name: '高麗菜' } as never }))
    expect(r.diffs).toEqual([{ label: '引用食品', from: '無糖豆漿', to: '高麗菜' }])
    expect(texts(r.meta)).toContain('引用 高麗菜')
    const unlinked = amendRow(mealAmendView({ target_id: 'm1', set: { food_id: null }, current, preview: { ...current, food_id: null } }), ctx)
    expect(unlinked.diffs).toEqual([{ label: '引用食品', from: '無糖豆漿', to: '—' }])
  })
  it('without a preview, set fields are applied as given; source is never a diff', () => {
    const r = amendRow(mealAmendView({ target_id: 'm1', set: { name: '豆漿大杯', meal_tag: 'snack', unit: '大杯' }, current }), ctx)
    expect(r.diffs).toEqual([
      { label: '品名', from: '豆漿', to: '豆漿大杯' },
      { label: '餐別', from: '午餐', to: '點心' },
      { label: '份量', from: '1 杯', to: '1 大杯' },
    ])
  })
  it('time change shows date and time', () => {
    const r = amendRow(mealAmendView({ target_id: 'm1', set: { eaten_at: '2026-12-08T10:00:00Z' }, current, preview: { ...current, eaten_at: '2026-12-08T10:00:00Z' } }), ctx)
    expect(r.diffs).toEqual([{ label: '時間', from: '2026-12-08 12:30', to: '2026-12-08 18:00' }])
  })
})
