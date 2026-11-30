import { describe, expect, it } from 'vitest'
import { AMEND_FIELDS, AMEND_LOCKED, amendFormLine, amendSet, changedFields } from './amendmentEdit'

const expense = {
  amount: '120',
  currency: 'TWD',
  merchant: 'm',
  item: 'i',
  note: '',
  category_id: 'c1',
  tag_ids: ['a', 'b'],
  budget_override_id: null,
}

describe('amendmentEdit', () => {
  it('金額 120 與 120.00 視為相同', () => {
    expect(amendSet('expense_line', { ...expense, amount: '120.00' }, expense)).toEqual({})
  })

  it('標籤順序不同視為相同', () => {
    expect(amendSet('expense_line', { ...expense, tag_ids: ['b', 'a'] }, expense)).toEqual({})
  })

  it('標籤增減視為差異', () => {
    expect(amendSet('expense_line', { ...expense, tag_ids: ['a'] }, expense)).toEqual({ tag_ids: ['a'] })
  })

  it('空字串的預算視為 null', () => {
    expect(amendSet('expense_line', { ...expense, budget_override_id: '' }, expense)).toEqual({})
    expect(amendSet('expense_line', { ...expense, budget_override_id: '' }, { ...expense, budget_override_id: 'b1' })).toEqual({
      budget_override_id: null,
    })
  })

  it('收入不送 basket_account_id', () => {
    const current = { amount: '5', currency: 'TWD', category_id: 'c', account_id: 'a', note: '', basket_account_id: 'x' }
    const submitted = { amount: '6', currency: 'TWD', category_id: 'c', account_id: 'a', note: '' }
    expect(amendSet('income_line', submitted, current)).toEqual({ amount: '6' })
  })

  it('轉帳只比較白名單', () => {
    const current = { amount_from: '1', amount_to: '1', fx_rate: null, note: '', from_account_id: 'a', to_account_id: 'b' }
    expect(amendSet('transfer', { ...current, from_account_id: 'z' }, current)).toEqual({})
  })

  it('fx_rate 空字串對 null 相同', () => {
    expect(changedFields({ fx_rate: '' }, { fx_rate: null }, ['fx_rate'])).toEqual({})
    expect(changedFields({ fx_rate: '31.5' }, { fx_rate: null }, ['fx_rate'])).toEqual({ fx_rate: '31.5' })
  })

  it('amendFormLine 以 set 覆蓋 current', () => {
    expect(amendFormLine('balance_snapshot', { amount: '1', account_id: 'a' }, { amount: '2' })).toEqual({ amount: '2', account_id: 'a' })
  })

  it('白名單與鎖定欄位', () => {
    expect(AMEND_FIELDS.balance_snapshot).toEqual(['amount'])
    expect(AMEND_LOCKED.investment_trade).toEqual(['account_id', 'symbol'])
    expect(AMEND_LOCKED.expense_line).toEqual([])
  })
  it('空字串與 0 視為差異，空字串與 undefined 視為相同', () => {
    expect(changedFields({ amount: '' }, { amount: '0' }, ['amount'])).toEqual({ amount: '' })
    expect(changedFields({ amount: '' }, {}, ['amount'])).toEqual({})
    expect(changedFields({ amount: ' ' }, { amount: null }, ['amount'])).toEqual({})
  })

  it('無法解析的數字視為有變更', () => {
    expect(changedFields({ amount: 'abc' }, { amount: 'abc' }, ['amount'])).toEqual({ amount: 'abc' })
  })

  it('fx_rate 比較', () => {
    expect(changedFields({ fx_rate: '31.50' }, { fx_rate: '31.5' }, ['fx_rate'])).toEqual({})
    expect(changedFields({ fx_rate: '31.5' }, { fx_rate: null }, ['fx_rate'])).toEqual({ fx_rate: '31.5' })
    expect(changedFields({ fx_rate: '' }, { fx_rate: '31.5' }, ['fx_rate'])).toEqual({ fx_rate: null })
  })
})
