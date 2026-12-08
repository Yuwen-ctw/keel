import { describe, expect, it } from 'vitest'
import { itemDef, FINANCE_KIND_OF } from './registry'
import type { ItemCtx } from './types'
import type { Account, Category } from '../catalog'

const cat = (id: string, name: string, parent: string | null = null, currency?: 'TWD' | 'USD'): Category => ({
  id, kind: 'expense', name, parent_id: parent, status: 'active', merged_into: null, currency,
})
const accounts: Account[] = [
  { id: 'a1', name: '永豐', currency: 'TWD', status: 'open', type: 'bank' },
  { id: 'a2', name: '富邦美元', currency: 'USD', status: 'open', type: 'bank' },
  { id: 'a3', name: '券商', currency: 'TWD', status: 'open', type: 'brokerage' },
]
function makeCtx(over: Partial<ItemCtx> = {}): ItemCtx {
  return {
    expenseCats: [cat('c0', '生活'), cat('c1', '吃', 'c0')],
    incomeCats: [cat('i1', '薪資')],
    budgetCats: [cat('b1', '餐費', null, 'TWD'), cat('b2', '美金', null, 'USD')],
    tagCats: [cat('t1', '外食')],
    accounts,
    accountName: (id) => accounts.find((a) => a.id === id)?.name ?? '帳戶',
    accountCurrency: (id) => (accounts.find((a) => a.id === id)?.currency === 'USD' ? 'USD' : 'TWD'),
    isKnownInstrument: (accountId, symbol) => accountId === 'a3' && symbol.trim().toUpperCase() === '2330',
    food: () => null,
    status: 'draft',
    occurredOn: '2026-12-08',
    ...over,
  }
}

const expense = { amount: '120', currency: 'TWD', merchant: '八方雲集', item: '鍋貼', note: '午餐', category_id: 'c1', tag_ids: ['t1'], budget_override_id: 'b1' }

describe('expense', () => {
  const def = itemDef('expense')
  it('expense row: merchant · item, amount, meta 分類／#標籤／預算／備註', () => {
    const r = def.row(expense, makeCtx())
    expect(r.label).toBe('支出')
    expect(r.main).toBe('八方雲集 · 鍋貼')
    expect(r.amount?.text).toBe('120')
    expect(r.meta.map((m) => m.text)).toEqual(['生活／吃', '#外食', '預算 餐費', '午餐'])
  })
  it('expense row falls back to item, then category', () => {
    expect(def.row({ ...expense, merchant: '' }, makeCtx()).main).toBe('鍋貼')
    expect(def.row({ ...expense, merchant: '', item: '' }, makeCtx()).main).toBe('生活／吃')
  })
  it('USD expense formats US$', () => {
    expect(def.row({ ...expense, amount: '12.5', currency: 'USD' }, makeCtx()).amount?.text).toBe('US$12.50')
  })
  it('catalog loading never shows uuid in row', () => {
    const r = def.row(expense, makeCtx({ expenseCats: null, tagCats: 'failed' }))
    expect(JSON.stringify(r)).not.toMatch(/c1|t1/)
    expect(r.main).toBe('八方雲集 · 鍋貼')
    expect(r.meta.map((m) => m.text)).toContain('…')
    expect(r.meta.map((m) => m.text)).toContain('（無法讀取）')
  })
  it('fields text: category, tags, budget, empty as —', () => {
    const f = (k: string) => def.fields.find((x) => x.key === k)!
    const ctx = makeCtx()
    expect(f('category_id').text(expense, ctx)).toBe('生活／吃')
    expect(f('tag_ids').text(expense, ctx)).toBe('外食')
    expect(f('budget_override_id').text(expense, ctx)).toBe('餐費')
    expect(f('budget_override_id').text({ ...expense, budget_override_id: null }, ctx)).toBe('—')
    expect(f('amount').text(expense, ctx)).toBe('120')
  })
  it('validate: blank amount → { amount: 請輸入金額 }', () => {
    expect(def.validate!({ ...expense, amount: ' ' }, makeCtx())).toEqual({ amount: '請輸入金額' })
    expect(def.validate!(expense, makeCtx())).toEqual({})
  })
  it('blank(): expense uses TWD and empty strings', () => {
    expect(def.blank!(makeCtx(), [])).toEqual({
      amount: '', currency: 'TWD', category_id: 'c0', merchant: '', item: '', note: '', tag_ids: [], budget_override_id: null,
    })
    expect(def.blank!(makeCtx({ expenseCats: null }), []).category_id).toBe('')
  })
})

describe('income', () => {
  const def = itemDef('income')
  const income = { amount: '50000', currency: 'TWD' as const, category_id: 'i1', account_id: 'a1', note: '' }
  it('income row prefixes +', () => {
    const r = def.row(income, makeCtx())
    expect(r.amount?.text).toBe('+50,000')
    expect(r.main).toBe('薪資')
    expect(r.meta.map((m) => m.text)).toEqual(['入帳 永豐'])
    expect(def.row({ ...income, note: '年終' }, makeCtx()).main).toBe('年終')
  })
  it('validate and blank', () => {
    expect(def.validate!({ ...income, amount: '' }, makeCtx())).toEqual({ amount: '請輸入金額' })
    expect(def.blank!(makeCtx(), [])).toMatchObject({ amount: '', currency: 'TWD', account_id: null, category_id: 'i1' })
  })
})

describe('budget_entry', () => {
  const def = itemDef('budget_entry')
  const line = { budget_id: 'b2', amount: '30', kind: 'withdrawal', note: '旅費' }
  it('row shows budget name, currency by budget, kind and note', () => {
    const r = def.row(line, makeCtx())
    expect(r.main).toBe('美金')
    expect(r.amount?.text).toBe('US$30')
    expect(r.meta.map((m) => m.text)).toEqual(['提領', '旅費'])
  })
  it('validate and blank', () => {
    expect(def.validate!({ ...line, amount: '' }, makeCtx())).toEqual({ amount: '請輸入金額' })
    expect(def.blank!(makeCtx(), [])).toMatchObject({ budget_id: 'b1', kind: 'allocation', amount: '' })
  })
})

describe('transfer', () => {
  const def = itemDef('transfer')
  it('transfer row: different currencies shows 轉出 → 轉入 and 匯率 meta', () => {
    const r = def.row(
      { from_account_id: 'a1', to_account_id: 'a2', amount_from: '3200', amount_to: '100', fx_rate: '32', note: '換匯' },
      makeCtx(),
    )
    expect(r.main).toBe('永豐 → 富邦美元')
    expect(r.amount?.text).toBe('3,200 → US$100')
    expect(r.meta.map((m) => m.text)).toEqual(['匯率 32', '換匯'])
  })
  it('same currency shows only amount_from', () => {
    const r = def.row(
      { from_account_id: 'a1', to_account_id: 'a3', amount_from: '500', amount_to: '500', fx_rate: null, note: '' },
      makeCtx(),
    )
    expect(r.amount?.text).toBe('500')
    expect(r.meta).toEqual([])
  })
  it('validate: to account, amount, and amount_to when cross currency', () => {
    const base = { from_account_id: 'a1', to_account_id: '', amount_from: '', amount_to: '', fx_rate: null, note: '' }
    expect(def.validate!(base, makeCtx())).toEqual({ to_account_id: '請選擇轉入帳戶', amount_from: '請輸入金額' })
    expect(def.validate!({ ...base, to_account_id: 'a2', amount_from: '1' }, makeCtx())).toEqual({ amount_to: '請輸入轉入金額' })
  })
})

describe('balance', () => {
  const def = itemDef('balance')
  it('balance row: delta shows signed delta and 餘額 原 → 新', () => {
    const r = def.row({ account_id: 'a1', amount: '9000', delta: '-1000', before: '10000' }, makeCtx())
    expect(r.main).toBe('永豐')
    expect(r.amount?.text).toBe('−1,000')
    expect(r.meta.map((m) => m.text)).toEqual(['餘額 10,000 → 9,000'])
  })
  it('balance row: no delta shows new amount', () => {
    const r = def.row({ account_id: 'a1', amount: '9000' }, makeCtx())
    expect(r.amount?.text).toBe('9,000')
    expect(r.meta).toEqual([])
  })
  it('no delta never shows 餘額 meta even with a prior value', () => {
    const r = def.row({ account_id: 'a1', amount: '9000', before: '10000' }, makeCtx())
    expect(r.amount?.text).toBe('9,000')
    expect(r.meta).toEqual([])
  })
  it('negative new balance is warn tone', () => {
    const r = def.row({ account_id: 'a1', amount: '-500', delta: '-1500', before: '1000' }, makeCtx())
    expect(r.meta).toEqual([{ text: '餘額 1,000 → −500', tone: 'warn' }])
  })
  it('discarded shows delta only', () => {
    const r = def.row({ account_id: 'a1', amount: '9000', delta: '500', before: '8500' }, makeCtx({ status: 'discarded' }))
    expect(r.amount?.text).toBe('+500')
    expect(r.meta).toEqual([])
  })
  it('validate delta mode vs amount mode', () => {
    expect(def.validate!({ account_id: 'a1', amount: '', delta: '' }, makeCtx())).toEqual({ delta: '請輸入增減金額' })
    expect(def.validate!({ account_id: 'a1', amount: ' ' }, makeCtx())).toEqual({ amount: '請輸入金額' })
  })
})

describe('trade', () => {
  const def = itemDef('trade')
  const line = { account_id: 'a3', symbol: '2330', name: '台積電', quantity: '10', price: '600', fee: '20', tax: '0', note: '' }
  it('trade row: total = qty × price + fee + tax', () => {
    const r = def.row(line, makeCtx())
    expect(r.main).toBe('2330 台積電')
    expect(r.amount?.text).toBe('6,020')
    expect(r.meta.map((m) => m.text)).toEqual(['買進 10 股 × 600', '手續費 20', '券商'])
  })
  it('sell when quantity negative; decimals exact', () => {
    const r = def.row({ ...line, quantity: '-2.5', price: '10.5', fee: '0' }, makeCtx())
    expect(r.meta[0].text).toBe('賣出 2.5 股 × 10.5')
    expect(r.amount?.text).toBe('26')
  })
  it('unparseable operand shows — instead of 0', () => {
    expect(def.row({ ...line, price: 'abc' }, makeCtx()).amount?.text).toBe('—')
    expect(def.row({ ...line, quantity: '1e3' }, makeCtx()).amount?.text).toBe('—')
    expect(def.row({ ...line, fee: 'x' }, makeCtx()).amount?.text).toBe('—')
    expect(def.row({ ...line, quantity: '' }, makeCtx()).amount?.text).toBe('—')
  })
  it('validate: quantity and price required', () => {
    expect(def.validate!({ ...line, quantity: '', price: '' }, makeCtx())).toEqual({ quantity: '請輸入數量', price: '請輸入價格' })
  })
  it('validate: known symbol needs no name or class', () => {
    expect(def.validate!({ ...line, name: '', asset_class: '' }, makeCtx())).toEqual({})
  })
  it('validate: unknown symbol requires name and class', () => {
    expect(def.validate!({ ...line, symbol: '9999', name: '', asset_class: '' }, makeCtx())).toEqual({
      name: '請輸入名稱',
      asset_class: '請選擇類別',
    })
    expect(def.validate!({ ...line, symbol: '9999', name: '新股', asset_class: 'stock' }, makeCtx())).toEqual({})
  })
  it('validate: blank symbol skips the instrument rule', () => {
    expect(def.validate!({ ...line, symbol: ' ', name: '' }, makeCtx())).toEqual({})
  })
  it('blank picks first brokerage account', () => {
    expect(def.blank!(makeCtx(), [])).toMatchObject({ account_id: 'a3', fee: '0', tax: '0' })
  })
})

describe('FINANCE_KIND_OF', () => {
  it('maps line kinds to item kinds', () => {
    expect(FINANCE_KIND_OF.expenses).toBe('expense')
    expect(FINANCE_KIND_OF.budget_entries).toBe('budget_entry')
    expect(FINANCE_KIND_OF.trades).toBe('trade')
  })
})
