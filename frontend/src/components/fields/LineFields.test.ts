import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { itemDef } from '../../lib/items/registry'
import BalanceFields from './BalanceFields.vue'
import BudgetEntryFields from './BudgetEntryFields.vue'
import ExpenseFields from './ExpenseFields.vue'
import IncomeFields from './IncomeFields.vue'
import TradeFields from './TradeFields.vue'
import TransferFields from './TransferFields.vue'

const cat = (id: string, name: string, over: Record<string, unknown> = {}) => ({
  id, kind: 'expense', name, parent_id: null, status: 'active', merged_into: null, ...over,
})
const categories = [cat('c1', '餐飲')]
const budgets = [
  cat('b1', '日常', { kind: 'budget', currency: 'TWD' }),
  cat('b2', '旅遊', { kind: 'budget', currency: 'USD' }),
]
const acct = (id: string, name: string, currency: string, type = 'bank') => ({ id, name, currency, type, status: 'active' })
const accounts = [acct('a1', '台幣戶', 'TWD'), acct('a2', '美元戶', 'USD'), acct('a3', '台幣二', 'TWD'), acct('a4', '證券戶', 'TWD', 'brokerage'), acct('a5', '現金', 'TWD', 'cash')]

const expense = { amount: '12', merchant: '', item: '', note: '', category_id: 'c1', tag_ids: [] as string[], budget_override_id: null, currency: 'TWD' as const }

const lastEmit = (w: ReturnType<typeof mount>) => {
  const list = w.emitted('update:modelValue')!
  return list[list.length - 1][0] as Record<string, unknown>
}

describe('六種明細欄位區', () => {
  it('registry 的 form 指向對應的欄位區', () => {
    expect(itemDef('expense').form).toBe(ExpenseFields)
    expect(itemDef('income').form).toBe(IncomeFields)
    expect(itemDef('budget_entry').form).toBe(BudgetEntryFields)
    expect(itemDef('transfer').form).toBe(TransferFields)
    expect(itemDef('balance').form).toBe(BalanceFields)
    expect(itemDef('trade').form).toBe(TradeFields)
  })

  it('每次輸入立即送出新物件，不保存自己的狀態', async () => {
    const w = mount(ExpenseFields, { props: { modelValue: expense, categories, tags: [], budgets } })
    await w.find('input[name="amount"]').setValue('99')
    const out = lastEmit(w)
    expect(out.amount).toBe('99')
    expect(out).not.toBe(expense)
    expect(expense.amount).toBe('12')
  })

  it('預算清單載入後才因幣別切換清除不符的預算', async () => {
    const line = { ...expense, currency: 'USD' as const, budget_override_id: 'b2' }
    const w = mount(ExpenseFields, { props: { modelValue: line, categories, tags: [], budgets, budgetsLoaded: false } })
    await w.setProps({ modelValue: { ...line, currency: 'TWD' } })
    expect(w.emitted('update:modelValue')).toBeUndefined() // 未載入：不清除
    await w.setProps({ budgetsLoaded: true })
    expect(lastEmit(w).budget_override_id).toBeNull()
  })

  it('USD 改 TWD 時清除 USD 預算', async () => {
    const line = { ...expense, currency: 'USD' as const, budget_override_id: 'b2' }
    const w = mount(ExpenseFields, { props: { modelValue: line, categories, tags: [], budgets } })
    await w.setProps({ modelValue: { ...line, currency: 'TWD' } })
    expect(lastEmit(w).budget_override_id).toBeNull()
  })

  it('鎖定欄位為 disabled', () => {
    const w = mount(ExpenseFields, { props: { modelValue: expense, categories, tags: [], budgets, locked: ['amount', 'category_id'] } })
    expect(w.find('input[name="amount"]').attributes('disabled')).toBeDefined()
    expect(w.find('select[name="category_id"]').attributes('disabled')).toBeDefined()
    expect(w.find('input[name="merchant"]').attributes('disabled')).toBeUndefined()
  })

  it('轉移修改提案：帳戶唯讀', () => {
    const line = { from_account_id: 'a1', to_account_id: 'a3', amount_from: '5', amount_to: '5', fx_rate: null, note: '' }
    const w = mount(TransferFields, { props: { modelValue: line, accounts, locked: ['from_account_id', 'to_account_id'] } })
    expect(w.find('select[name="from_account_id"]').attributes('disabled')).toBeDefined()
    expect(w.find('select[name="to_account_id"]').attributes('disabled')).toBeDefined()
    expect(w.find('input[name="amount_from"]').attributes('disabled')).toBeUndefined()
  })

  it('轉移改選跨幣別帳戶時清掉轉入金額與匯率', async () => {
    const line = { from_account_id: 'a1', to_account_id: 'a3', amount_from: '5', amount_to: '5', fx_rate: '2', note: '' }
    const w = mount(TransferFields, { props: { modelValue: line, accounts } })
    await w.find('select[name="to_account_id"]').setValue('a2')
    const out = lastEmit(w)
    expect(out.to_account_id).toBe('a2')
    expect(out.amount_to).toBe('')
    expect(out.fx_rate).toBe('')
  })

  it('預算異動類型選項用「撥入」', () => {
    const w = mount(BudgetEntryFields, { props: { modelValue: { budget_id: 'b1', kind: 'allocation', amount: '1', note: '' }, budgets } })
    expect(w.find('select[name="kind"]').findAll('option').map((o) => o.text())).toEqual(['撥入', '提領', '移轉'])
  })

  it('餘額切到增減時送出 delta 並清掉金額', async () => {
    const w = mount(BalanceFields, { props: { modelValue: { account_id: 'a5', amount: '100' }, accounts } })
    await w.findAll('.seg button')[1].trigger('click')
    const out = lastEmit(w)
    expect(out.delta).toBe('')
    expect(out.amount).toBe('')
  })

  it('投資：有 isKnown 且代號未知時才顯示名稱與類別', () => {
    const line = { account_id: 'a4', symbol: 'ZZZ', quantity: '1', price: '1', fee: '0', tax: '0', note: '' }
    const w = mount(TradeFields, { props: { modelValue: line, accounts, isKnown: () => false } })
    expect(w.find('input[name="name"]').exists()).toBe(true)
    const w2 = mount(TradeFields, { props: { modelValue: line, accounts, isKnown: () => true } })
    expect(w2.find('input[name="name"]').exists()).toBe(false)
  })

  it('鎖定欄位操作不送出變更', async () => {
    const w = mount(ExpenseFields, { props: { modelValue: expense, categories, tags: [], budgets, locked: ['amount'] } })
    await w.find('input[name="amount"]').setValue('77')
    expect(w.emitted('update:modelValue')).toBeUndefined()
  })

  it('收入換帳戶時同步更新幣別', async () => {
    const line = { amount: '1', category_id: 'c1', account_id: null, note: '', currency: 'TWD' as const }
    const w = mount(IncomeFields, { props: { modelValue: line, categories, accounts } })
    await w.find('select[name="account_id"]').setValue('a2')
    const out = lastEmit(w)
    expect(out.account_id).toBe('a2')
    expect(out.currency).toBe('USD')
  })

  it('轉移同幣別限定：換轉出帳戶時轉入帳戶自動換成第一個可選的', async () => {
    const accs = [acct('x1', '甲', 'TWD'), acct('x2', '乙', 'TWD'), acct('y1', '丙', 'USD'), acct('y2', '丁', 'USD')]
    const line = { from_account_id: 'x1', to_account_id: 'x2', amount_from: '5', amount_to: '5', fx_rate: null, note: '' }
    const w = mount(TransferFields, { props: { modelValue: line, accounts: accs, sameCurrency: true } })
    await w.find('select[name="from_account_id"]').setValue('y1')
    const out = lastEmit(w)
    expect(out.from_account_id).toBe('y1')
    expect(out.to_account_id).toBe('y2')
  })

  it('餘額：點選目前的模式不改值', async () => {
    const w = mount(BalanceFields, { props: { modelValue: { account_id: 'a5', amount: '100' }, accounts } })
    await w.findAll('.seg button')[0].trigger('click')
    expect(w.emitted('update:modelValue')).toBeUndefined()
    const w2 = mount(BalanceFields, { props: { modelValue: { account_id: 'a5', amount: '', delta: '5' }, accounts } })
    await w2.findAll('.seg button')[1].trigger('click')
    expect(w2.emitted('update:modelValue')).toBeUndefined()
  })

  it('餘額：同時有 delta 與 amount 的明細切到設定餘額時保留金額', async () => {
    const w = mount(BalanceFields, { props: { modelValue: { account_id: 'a5', amount: '900', delta: '-100' }, accounts } })
    await w.findAll('.seg button')[0].trigger('click')
    const out = lastEmit(w)
    expect(out.amount).toBe('900')
    expect('delta' in out).toBe(false)
  })

  it('餘額：換成非現金帳戶時只清增減，保留金額', async () => {
    const line = { account_id: 'a5', amount: '900', delta: '-100' }
    const w = mount(BalanceFields, { props: { modelValue: line, accounts } })
    await w.setProps({ modelValue: { ...line, account_id: 'a1' } })
    const out = lastEmit(w)
    expect(out.amount).toBe('900')
    expect('delta' in out).toBe(false)
  })
})
