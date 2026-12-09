import { describe, expect, it } from 'vitest'
import type { EventDoc } from '../events'
import { templateAdapter, templateDeduction } from './events'
import { addEntry, initSheet, removeCurrent, updateEntry, validateAll, type SheetState } from './sheet'
import { deductAccount, hiddenDeduction, setDeductAccount, settleDeduction, templateDirtyCount } from './template'
import { makeTestCtx } from './testCtx'

const ctx = makeTestCtx()
const exp = (amount: string) => ({ amount, currency: 'TWD', merchant: '房東', item: '', note: '', category_id: 'c1', tag_ids: [], budget_override_id: null })
const bal = (delta: string | undefined, account_id = 'a1') => ({ account_id, amount: '0', ...(delta === undefined ? {} : { delta }) })
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const tpl = (finance: Record<string, unknown>): EventDoc<any> => ({ id: 't1', kind: 'general', status: 'draft', occurred_on: '', note: '', payload: { finance } })
const adapter = templateAdapter(true)
const open = (finance: Record<string, unknown>): [SheetState, EventDoc] => {
  const ev = tpl(finance)
  return [initSheet(adapter, ev, 0, ctx), ev]
}
const expenseId = (s: SheetState) => s.entries.find((e) => e.kind === 'expense')!.id

describe('templateDeduction', () => {
  it('只有一筆支出、至多一筆增減餘額時成立', () => {
    expect(templateDeduction(open({ expenses: [exp('100')] })[0].entries)?.balance).toBeNull()
    expect(templateDeduction(open({ expenses: [exp('100')], balances: [bal('-100')] })[0].entries)?.balance?.kind).toBe('balance')
  })
  it('其他種類、兩筆支出、兩筆餘額、設定餘額時不成立', () => {
    expect(templateDeduction(open({ expenses: [exp('100')], incomes: [{ amount: '1', category_id: 'i1', account_id: 'a1', note: '' }] })[0].entries)).toBeNull()
    expect(templateDeduction(open({ expenses: [exp('1'), exp('2')] })[0].entries)).toBeNull()
    expect(templateDeduction(open({ expenses: [exp('1')], balances: [bal('-1'), bal('-2')] })[0].entries)).toBeNull()
    expect(templateDeduction(open({ expenses: [exp('1')], balances: [bal(undefined)] })[0].entries)).toBeNull()
    expect(templateDeduction(open({ balances: [bal('-1')] })[0].entries)).toBeNull()
  })
})

describe('templateAdapter', () => {
  it('沒有事件日期；扣款餘額依支出金額送出', () => {
    const [s, ev] = open({ expenses: [exp('100')], balances: [bal('-100')] })
    expect(s.date).toBeNull()
    const next = updateEntry(s, expenseId(s), exp('250'))
    expect(adapter.payload(ev, next.entries, null).payload).toEqual({
      finance: { expenses: [exp('250')], balances: [{ account_id: 'a1', delta: '-250' }] },
    })
  })
  it('沒有 deduction 時與一般記帳相同', () => {
    const plain = templateAdapter(false)
    const ev = tpl({ expenses: [exp('100')], balances: [bal('-100')] })
    const s = initSheet(plain, ev, 0, ctx)
    expect(plain.payload(ev, s.entries, null).payload).toEqual({ finance: { expenses: [exp('100')], balances: [bal('-100')] } })
    expect(plain.locate('finance.balances[0].account_id', s.entries)).toEqual({ id: 1, field: 'account_id' })
  })
  it('balances[0] 錯誤在條件成立時歸到支出的扣款帳戶欄位，不成立時歸到餘額項目', () => {
    const [s] = open({ expenses: [exp('100')], balances: [bal('-100')] })
    expect(adapter.locate('finance.balances[0].account_id', s.entries)).toEqual({ id: 0, field: 'deduct_account' })
    expect(adapter.locate('balances[0]', s.entries)).toEqual({ id: 0, field: 'deduct_account' })
    expect(adapter.locate('expenses[0].amount', s.entries)).toEqual({ id: 0, field: 'amount' })
    const more = addEntry(s, 'income', ctx)
    expect(adapter.locate('finance.balances[0].account_id', more.entries)).toEqual({ id: 1, field: 'account_id' })
  })
})

describe('扣款帳戶', () => {
  it('換帳戶：扣款餘額換帳戶，算一項變更；支出也改時仍算一項', () => {
    const [s] = open({ expenses: [exp('100')], balances: [bal('-100')] })
    expect(hiddenDeduction(s)).toBe(1)
    expect(templateDirtyCount(s, ctx)).toBe(0)
    const a = setDeductAccount(s, 'a2')
    expect(deductAccount(a)).toBe('a2')
    expect(templateDirtyCount(a, ctx)).toBe(1)
    expect(templateDirtyCount(updateEntry(a, 0, exp('300')), ctx)).toBe(1)
  })
  it('不扣款後再選：恢復原本的扣款餘額，不新增', () => {
    const [s] = open({ expenses: [exp('100')], balances: [bal('-100')] })
    const none = setDeductAccount(s, null)
    expect(deductAccount(none)).toBeNull()
    expect(none.entries.find((e) => e.kind === 'balance')!.removed).toBe(true)
    expect(templateDirtyCount(none, ctx)).toBe(1)
    const back = setDeductAccount(none, 'a1')
    expect(back.entries.filter((e) => e.kind === 'balance')).toHaveLength(1)
    expect(templateDirtyCount(back, ctx)).toBe(0)
  })
  it('原本沒有扣款：選帳戶新增扣款餘額，再選不扣款直接刪除', () => {
    const [s] = open({ expenses: [exp('100')] })
    const a = setDeductAccount(s, 'a1')
    expect(a.entries).toHaveLength(2)
    expect(hiddenDeduction(a)).toBe(a.entries[1].id)
    expect(setDeductAccount(a, null).entries).toHaveLength(1)
  })
  it('換帳戶清除扣款帳戶欄位的錯誤，保留其他欄位的錯誤', () => {
    const [s] = open({ expenses: [exp('100')], balances: [bal('-100')] })
    const withErr = { ...s, errors: new Map([[0, { deduct_account: '帳戶已停用', amount: '錯' }]]) }
    expect(setDeductAccount(withErr, 'a2').errors.get(0)).toEqual({ amount: '錯' })
  })
  it('驗證略過扣款餘額', () => {
    const [s] = open({ expenses: [exp('100')] })
    const a = setDeductAccount(s, 'a1')
    expect(validateAll(a, ctx, new Map(), hiddenDeduction(a)).errors.size).toBe(0)
  })
})

describe('記住扣款餘額', () => {
  it('開啟時條件成立才記下；之後同樣形狀的其他餘額不是扣款', () => {
    const [s] = open({ expenses: [exp('100')] })
    const added = addEntry(s, 'balance', ctx)
    const id = added.current
    const withDelta = updateEntry(added, id, { account_id: 'a1', amount: '', delta: '500' })
    expect(templateDeduction(withDelta.entries)).toBeNull()
    expect(hiddenDeduction(withDelta)).toBeNull()
    expect(adapter.payload(tpl({}), withDelta.entries, null).payload).toEqual({
      finance: { expenses: [exp('100')], balances: [{ account_id: 'a1', amount: '', delta: '500' }] },
    })
  })
  it('開啟時有兩筆餘額：移除一筆後另一筆仍是一般項目', () => {
    const [s] = open({ expenses: [exp('100')], balances: [bal('-100'), bal('-30', 'a2')] })
    const removed = removeCurrent({ ...s, current: 1 })
    expect(templateDeduction(removed.entries)).toBeNull()
    expect(adapter.locate('balances[0].delta', removed.entries)).toEqual({ id: 2, field: 'delta' })
  })
  it('兩筆未記下的餘額都移除後選扣款帳戶：新增扣款，不恢復未記下的餘額；兩筆移除各算一項', () => {
    const [s] = open({ expenses: [exp('100')], balances: [bal('-100'), bal('-30', 'a2')] })
    const none = removeCurrent(removeCurrent({ ...s, current: 1 }))
    expect(templateDeduction(none.entries)?.balance).toBeNull()
    expect(templateDirtyCount(none, ctx)).toBe(2)
    const a = setDeductAccount(none, 'a1')
    expect(a.entries.filter((e) => e.kind === 'balance' && e.removed)).toHaveLength(2)
    expect(hiddenDeduction(a)).toBe(a.entries.at(-1)!.id)
    expect(a.entries.at(-1)!.source).toBeNull()
  })
})

describe('settleDeduction', () => {
  it('新增收入：扣款餘額成為一般項目，增減依目前支出金額', () => {
    const [s0] = open({ expenses: [exp('100')], balances: [bal('-100')] })
    const s = updateEntry(s0, 0, exp('250'))
    const added = addEntry(s, 'income', ctx)
    const settled = settleDeduction(s, added)
    expect(settled.entries.find((e) => e.kind === 'balance')!.value.delta).toBe('-250')
  })
  it('移除收入後目前項目落在扣款餘額：改為支出', () => {
    const [s0] = open({ expenses: [exp('100')], balances: [bal('-100')] })
    const withIncome = addEntry(s0, 'income', ctx)
    const removed = removeCurrent(withIncome)
    expect(removed.current).toBe(1)
    expect(settleDeduction(withIncome, removed).current).toBe(0)
  })
  it('條件沒有改變時原樣回傳', () => {
    const [s] = open({ expenses: [exp('100')], balances: [bal('-100')] })
    const next = updateEntry(s, 0, exp('300'))
    expect(settleDeduction(s, next)).toBe(next)
  })
})
