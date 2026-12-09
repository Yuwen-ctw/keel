import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'

// 目錄取自 useCatalog 的案例：請求一直不回應（載入中）
const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import { resetCatalog } from '../../lib/catalog'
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

describe('欄位區的原值比對', () => {
  const cats = [cat('c0', '生活'), cat('c1', '吃', { parent_id: 'c0' }), cat('c2', '交通')]
  const fieldOf = (w: ReturnType<typeof mount>, selector: string) => w.find(selector).element.closest('.ff')!
  const markOf = (w: ReturnType<typeof mount>, selector: string) => fieldOf(w, selector).querySelector('.orig')

  it('與原值不同的欄位黃底，原值以定義的欄位文字顯示（分類為「上層／子分類」）', () => {
    const line = { ...expense, category_id: 'c2' }
    const w = mount(ExpenseFields, { props: { modelValue: line, categories: cats, tags: [], budgets, original: { category_id: 'c1' } } })
    expect(fieldOf(w, 'select[name="category_id"]').classList).toContain('changed')
    expect(markOf(w, 'select[name="category_id"]')!.textContent).toContain('原本：生活／吃')
    // 沒有原值的欄位不標示
    expect(markOf(w, 'input[name="merchant"]')).toBeNull()
  })

  it('值與原值文字相同時不標示', () => {
    const w = mount(ExpenseFields, { props: { modelValue: expense, categories: cats, tags: [], budgets, original: { amount: '12.0', category_id: 'c1' } } })
    expect(fieldOf(w, 'input[name="amount"]').classList).not.toContain('changed')
    expect(fieldOf(w, 'select[name="category_id"]').classList).not.toContain('changed')
  })

  it('按「還原」把該鍵設回原值', async () => {
    const line = { ...expense, amount: '99', merchant: '新店' }
    const w = mount(ExpenseFields, { props: { modelValue: line, categories: cats, tags: [], budgets, original: { amount: '12', merchant: '舊店' } } })
    expect(markOf(w, 'input[name="amount"]')!.textContent).toContain('原本：12')
    await w.find('input[name="amount"]').element.closest('.ff')!.querySelector('button.restore')!.dispatchEvent(new Event('click'))
    const out = lastEmit(w)
    expect(out.amount).toBe('12')
    expect(out.merchant).toBe('新店')
  })

  it('標籤以名稱比對，還原整組標籤', async () => {
    const tags = [cat('t1', '外食', { kind: 'tag' }), cat('t2', '公司', { kind: 'tag' })]
    const line = { ...expense, tag_ids: ['t2'] }
    const w = mount(ExpenseFields, { props: { modelValue: line, categories: cats, tags, budgets, original: { tag_ids: ['t1'] } } })
    const box = w.find('fieldset.ff, .ff fieldset').element.closest('.ff')!
    expect(box.classList).toContain('changed')
    expect(box.querySelector('.orig')!.textContent).toContain('原本：外食')
    ;(box.querySelector('button.restore') as HTMLButtonElement).click()
    expect(lastEmit(w).tag_ids).toEqual(['t1'])
  })

  it('目錄載入中時原值顯示「…」，不出現 UUID', () => {
    resetCatalog()
    apiMock.mockReset()
    apiMock.mockImplementation(() => new Promise(() => {}))
    const line = { ...expense, category_id: 'c2' }
    const w = mount(ExpenseFields, { props: { modelValue: line, original: { category_id: 'c1' } } })
    const box = fieldOf(w, 'select[name="category_id"]')
    expect(box.classList).toContain('changed')
    expect(box.querySelector('.orig')!.textContent).toContain('原本：…')
    expect(box.textContent).not.toContain('c1')
    resetCatalog()
  })

  it('停用時「還原」停用', () => {
    const line = { ...expense, amount: '99' }
    const w = mount(ExpenseFields, { props: { modelValue: line, categories: cats, tags: [], budgets, original: { amount: '12' }, disabled: true } })
    expect(fieldOf(w, 'input[name="amount"]').querySelector('button.restore')!.hasAttribute('disabled')).toBe(true)
  })

  it('收入：入帳帳戶以名稱顯示原值', () => {
    const line = { amount: '1', category_id: 'c1', account_id: 'a3', note: '', currency: 'TWD' as const }
    const w = mount(IncomeFields, { props: { modelValue: line, categories, accounts, original: { account_id: 'a1' } } })
    expect(markOf(w, 'select[name="account_id"]')!.textContent).toContain('原本：台幣戶')
  })

  it('預算異動、轉移、餘額、投資：金額依幣別格式化顯示原值', () => {
    const be = mount(BudgetEntryFields, { props: { modelValue: { budget_id: 'b2', kind: 'allocation', amount: '5', note: '' }, budgets, original: { amount: '3' } } })
    expect(markOf(be, 'input[name="amount"]')!.textContent).toContain('原本：US$3')
    const tr = mount(TransferFields, { props: { modelValue: { from_account_id: 'a1', to_account_id: 'a3', amount_from: '5', amount_to: '5', fx_rate: null, note: '' }, accounts, original: { amount_from: '1000' } } })
    expect(markOf(tr, 'input[name="amount_from"]')!.textContent).toContain('原本：1,000')
    const ba = mount(BalanceFields, { props: { modelValue: { account_id: 'a2', amount: '5' }, accounts, original: { amount: '7' } } })
    expect(markOf(ba, 'input[name="amount"]')!.textContent).toContain('原本：US$7')
    const td = mount(TradeFields, { props: { modelValue: { account_id: 'a4', symbol: '2330', quantity: '2', price: '10', fee: '0', tax: '0', note: '' }, accounts, original: { quantity: '1' } } })
    expect(markOf(td, 'input[name="quantity"]')!.textContent).toContain('原本：1')
  })

  it('支出：已封存的原預算依 original 保留在選單，切換項目後跟著更新', async () => {
    const bs = [...budgets, cat('bx', '舊預算', { kind: 'budget', currency: 'TWD', status: 'archived' }), cat('by', '另一舊預算', { kind: 'budget', currency: 'TWD', status: 'archived' })]
    const names = (w: ReturnType<typeof mount>) => w.find('select[name="budget_override_id"]').findAll('option').map((o) => o.text())
    const w = mount(ExpenseFields, { props: { modelValue: { ...expense, budget_override_id: null }, categories, tags: [], budgets: bs, original: { budget_override_id: 'bx' } } })
    expect(names(w)).toContain('舊預算')
    await w.setProps({ modelValue: { ...expense, budget_override_id: null }, original: { budget_override_id: 'by' } })
    expect(names(w)).toContain('另一舊預算')
    expect(names(w)).not.toContain('舊預算')
  })

  it('收入：帳戶清單晚到時依帳戶修正幣別', async () => {
    const line = { amount: '1', category_id: 'c1', account_id: 'a2', note: '', currency: 'TWD' as const }
    const w = mount(IncomeFields, { props: { modelValue: line, categories, accounts: [] } })
    expect(w.emitted('update:modelValue')).toBeUndefined()
    await w.setProps({ accounts })
    expect(lastEmit(w).currency).toBe('USD')
  })

  it('投資：類別與原值不同時標示並可還原', async () => {
    const line = { account_id: 'a4', symbol: 'ZZZ', name: '新', asset_class: 'bond', quantity: '1', price: '1', fee: '0', tax: '0', note: '' }
    const w = mount(TradeFields, { props: { modelValue: line, accounts, isKnown: () => false, original: { asset_class: 'equity' } } })
    expect(markOf(w, 'select[name="asset_class"]')!.textContent).toContain('原本：股票')
    ;(fieldOf(w, 'select[name="asset_class"]').querySelector('button.restore') as HTMLButtonElement).click()
    expect(lastEmit(w).asset_class).toBe('equity')
  })

  it('餘額：原本為設定餘額、目前改為增減時標示，還原回到設定餘額', async () => {
    const w = mount(BalanceFields, { props: { modelValue: { account_id: 'a5', amount: '', delta: '-100' }, accounts, original: { amount: '900' } } })
    const box = fieldOf(w, 'input[name="delta"]')
    expect(box.classList).toContain('changed')
    expect(box.querySelector('.orig')!.textContent).toContain('原本：設定餘額 900')
    ;(box.querySelector('button.restore') as HTMLButtonElement).click()
    const out = lastEmit(w)
    expect(out.amount).toBe('900')
    expect('delta' in out).toBe(false)
  })

  it('餘額：原本為增減、目前改為設定餘額時標示，還原回到增減', async () => {
    const w = mount(BalanceFields, { props: { modelValue: { account_id: 'a5', amount: '800' }, accounts, original: { amount: '900', delta: '-100' } } })
    const box = fieldOf(w, 'input[name="amount"]')
    expect(box.querySelector('.orig')!.textContent).toContain('原本：增減 −100')
    ;(box.querySelector('button.restore') as HTMLButtonElement).click()
    expect(lastEmit(w)).toMatchObject({ amount: '900', delta: '-100' })
  })
})
