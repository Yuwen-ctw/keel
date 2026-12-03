import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import IncomeForm from './IncomeForm.vue'
import BudgetEntryForm from './BudgetEntryForm.vue'
import TransferForm from './TransferForm.vue'
import TradeForm from './TradeForm.vue'
import ExpenseForm from './ExpenseForm.vue'
import BalanceForm from './BalanceForm.vue'

const cat = (id: string, name: string, status = 'active') => ({
  id,
  kind: 'income',
  name,
  parent_id: null,
  status,
  merged_into: null,
})
const acct = (id: string, name: string, currency: string, type = 'bank', status = 'active') => ({
  id,
  name,
  currency,
  type,
  status,
})

const accounts = [
  acct('a1', '台幣戶', 'TWD'),
  acct('a2', '美元戶', 'USD'),
  acct('a3', '台幣二', 'TWD'),
  acct('a4', '證券戶', 'TWD', 'brokerage'),
  acct('a5', '舊帳戶', 'TWD', 'bank', 'closed'),
  acct('a6', '現金', 'TWD', 'cash'),
  acct('a7', '信用卡', 'TWD', 'credit_card'),
]

async function submit(w: ReturnType<typeof mount>) {
  await w.find('form').trigger('submit')
}
function last(w: ReturnType<typeof mount>) {
  return w.emitted('submit')![0][0] as Record<string, unknown>
}

describe('IncomeForm', () => {
  const line = { amount: '100', category_id: 'i1', account_id: null, note: '', basket_account_id: 'b1' }
  const mountIt = (props: Record<string, unknown> = {}) =>
    mount(IncomeForm, { props: { line, categories: [cat('i1', '薪資'), cat('i2', '舊分類', 'archived')], accounts, ...props } })

  it('選 USD 帳戶後送出帶帳戶幣別，並保留未編輯欄位', async () => {
    const w = mountIt()
    await w.find('select[name="account_id"]').setValue('a2')
    await submit(w)
    const out = last(w)
    expect(out.currency).toBe('USD')
    expect(out.account_id).toBe('a2')
    expect(out.basket_account_id).toBe('b1')
  })

  it('已封存的分類與已關閉的帳戶不出現在選項，除非為目前選中', () => {
    const w = mountIt({ line: { ...line, category_id: 'i2', account_id: 'a5' } })
    expect(w.find('select[name="category_id"]').findAll('option').map((o) => o.element.value)).toEqual(['i1', 'i2'])
    expect(w.find('select[name="account_id"]').findAll('option').map((o) => o.element.value)).toContain('a5')
    const w2 = mountIt()
    expect(w2.find('select[name="account_id"]').findAll('option').map((o) => o.element.value)).not.toContain('a5')
  })

  it('金額空白不送出並顯示提示；errors 顯示在金額下方', async () => {
    const w = mountIt({ line: { ...line, amount: '' }, errors: { amount: '金額錯誤' } })
    await submit(w)
    expect(w.emitted('submit')).toBeUndefined()
    expect(w.text()).toContain('請輸入金額')
    const w2 = mountIt({ errors: { amount: '金額錯誤' } })
    expect(w2.text()).toContain('金額錯誤')
  })
})

describe('BudgetEntryForm', () => {
  const line = { budget_id: 'b1', amount: '500', kind: 'allocation', note: '', budget_override_id: 'x' }
  const budgets = [
    { ...cat('b1', '旅遊', 'archived'), kind: 'budget', currency: 'USD' as const },
    { ...cat('b2', '生活'), kind: 'budget', currency: 'TWD' as const },
    { ...cat('b3', '封存'), kind: 'budget', status: 'archived', currency: 'TWD' as const },
  ]
  const mountIt = (props: Record<string, unknown> = {}) => mount(BudgetEntryForm, { props: { line, budgets, ...props } })

  it('改金額與類型後送出，並保留未編輯欄位', async () => {
    const w = mountIt()
    await w.find('input[name="amount"]').setValue('800')
    await w.find('select[name="kind"]').setValue('withdrawal')
    await submit(w)
    const out = last(w)
    expect(out.kind).toBe('withdrawal')
    expect(out.amount).toBe('800')
    expect(out.budget_override_id).toBe('x')
  })

  it('預算選項包含已封存但目前選中的預算，並顯示其幣別', () => {
    const w = mountIt()
    expect(w.find('select[name="budget_id"]').findAll('option').map((o) => o.element.value)).toEqual(['b1', 'b2'])
    expect(w.text()).toContain('USD')
  })

  it('金額空白不送出；errors 顯示', async () => {
    const w = mountIt({ line: { ...line, amount: '' } })
    await submit(w)
    expect(w.emitted('submit')).toBeUndefined()
    expect(w.text()).toContain('請輸入金額')
    expect(mountIt({ errors: { amount: '金額錯誤' } }).text()).toContain('金額錯誤')
  })
})

describe('TransferForm', () => {
  const line = { from_account_id: 'a1', to_account_id: 'a3', amount_from: '100', amount_to: '100', fx_rate: null, note: '' }
  const mountIt = (l: Record<string, unknown> = line, props: Record<string, unknown> = {}) =>
    mount(TransferForm, { props: { line: l as never, accounts, ...props } })

  it('sameCurrency：轉出選單只列有同幣別夥伴的帳戶', () => {
    const w = mountIt(line, { sameCurrency: true })
    const from = w.find('select[name="from_account_id"]').findAll('option').map((o) => o.attributes('value'))
    expect(from).toEqual(['a1', 'a3', 'a4', 'a6', 'a7']) // a2 是唯一的 USD 帳戶、a5 已關閉，都不列
  })

  it('sameCurrency：初始轉入帳戶已不可選時，掛載即換成第一個可選帳戶', () => {
    const w = mountIt({ ...line, to_account_id: 'gone' }, { sameCurrency: true })
    expect((w.find('select[name="to_account_id"]').element as HTMLSelectElement).value).toBe('a3')
  })

  it('沒有轉入帳戶時在本地提示，不送出', async () => {
    const w = mountIt({ ...line, from_account_id: 'a2', to_account_id: '' }, { sameCurrency: true })
    await submit(w)
    expect(w.emitted('submit')).toBeUndefined()
    expect(w.find('select[name="to_account_id"]').element.closest('.field')!.textContent).toContain('請選擇轉入帳戶')
  })

  it('同幣別沒有轉入金額與匯率，送出 amount_to 等於 amount_from 且 fx_rate 為 null', async () => {
    const w = mountIt()
    expect(w.find('input[name="amount_to"]').exists()).toBe(false)
    expect(w.find('input[name="fx_rate"]').exists()).toBe(false)
    await w.find('input[name="amount_from"]').setValue('250')
    await submit(w)
    const out = last(w)
    expect(out.amount_to).toBe('250')
    expect(out.fx_rate).toBeNull()
  })

  it('跨幣別顯示兩欄並送出填入值', async () => {
    const w = mountIt({ ...line, to_account_id: 'a2' })
    await w.find('input[name="amount_to"]').setValue('3.2')
    await w.find('input[name="fx_rate"]').setValue('31.25')
    await submit(w)
    const out = last(w)
    expect(out.amount_to).toBe('3.2')
    expect(out.fx_rate).toBe('31.25')
  })

  it('由同幣別改為跨幣別時清空轉入金額與匯率', async () => {
    const w = mountIt()
    await w.find('select[name="to_account_id"]').setValue('a2')
    expect((w.find('input[name="amount_to"]').element as HTMLInputElement).value).toBe('')
    expect((w.find('input[name="fx_rate"]').element as HTMLInputElement).value).toBe('')
  })

  it('金額空白不送出；errors 顯示', async () => {
    const w = mountIt({ ...line, amount_from: '' })
    await submit(w)
    expect(w.emitted('submit')).toBeUndefined()
    expect(w.text()).toContain('請輸入金額')
    expect(mountIt(line, { errors: { amount_from: '金額錯誤' } }).text()).toContain('金額錯誤')
  })
})

describe('TradeForm', () => {
  const line = {
    account_id: 'a4',
    symbol: '0050',
    name: '元大台灣50',
    asset_class: 'etf',
    quantity: '10',
    price: '150',
    fee: '0',
    tax: '0',
    note: '',
  }
  const mountIt = (l: Record<string, unknown> = line, props: Record<string, unknown> = {}) =>
    mount(TradeForm, { props: { line: l as never, accounts, ...props } })

  it('帳戶選項只有證券帳戶；數量改為 -10 後保留 name 與 asset_class', async () => {
    const w = mountIt()
    expect(w.find('select[name="account_id"]').findAll('option').map((o) => o.element.value)).toEqual(['a4'])
    await w.find('input[name="quantity"]').setValue('-10')
    await submit(w)
    const out = last(w)
    expect(out.quantity).toBe('-10')
    expect(out.name).toBe('元大台灣50')
    expect(out.asset_class).toBe('etf')
  })

  it('手續費與稅空白時送出 0', async () => {
    const w = mountIt()
    await w.find('input[name="fee"]').setValue('')
    await w.find('input[name="tax"]').setValue('  ')
    await submit(w)
    const out = last(w)
    expect(out.fee).toBe('0')
    expect(out.tax).toBe('0')
  })

  it('數量空白不送出；errors 顯示', async () => {
    const w = mountIt({ ...line, quantity: '' })
    await submit(w)
    expect(w.emitted('submit')).toBeUndefined()
    expect(w.text()).toContain('請輸入數量')
    expect(mountIt(line, { errors: { quantity: '數量錯誤' } }).text()).toContain('數量錯誤')
  })
})

describe('BalanceForm', () => {
  const line = { account_id: 'a1', amount: '1000' }
  const mountIt = (l: Record<string, unknown> = line, props: Record<string, unknown> = {}) =>
    mount(BalanceForm, { props: { line: l as never, accounts, ...props } })

  it('BalanceForm 顯示帳戶與金額並送出', async () => {
    const w = mountIt()
    expect((w.find('select[name="account_id"]').element as HTMLSelectElement).value).toBe('a1')
    expect(w.text()).toContain('TWD')
    await w.find('input[name="amount"]').setValue('1200')
    await submit(w)
    expect(last(w)).toEqual({ account_id: 'a1', amount: '1200' })
  })

  it('BalanceForm 金額空白時不送出', async () => {
    const w = mountIt({ ...line, amount: '' })
    await submit(w)
    expect(w.emitted('submit')).toBeUndefined()
    expect(w.text()).toContain('請輸入金額')
  })

  it('BalanceForm 帳戶列未關閉的帳戶，目前值為已關閉帳戶時仍列出', () => {
    const ids = (w: ReturnType<typeof mount>) =>
      w.find('select[name="account_id"]').findAll('option').map((o) => o.element.value)
    expect(ids(mountIt())).not.toContain('a5')
    expect(ids(mountIt({ account_id: 'a5', amount: '1' }))).toContain('a5')
  })

  it('BalanceForm locked 帳戶停用', async () => {
    const w = mountIt(line, { locked: ['account_id'] })
    expect(w.find('select[name="account_id"]').attributes('disabled')).toBeDefined()
    await submit(w)
    expect(last(w).account_id).toBe('a1')
  })

  it('現金帳戶可切換設定餘額與增減，切換時清空另一欄', async () => {
    const w = mountIt({ account_id: 'a6', amount: '1000', before: '900' })
    const btn = (t: string) => w.findAll('.seg button').find((b) => b.text() === t)!
    expect(w.find('input[name="amount"]').exists()).toBe(true)
    await btn('增減').trigger('click')
    expect(w.find('input[name="amount"]').exists()).toBe(false)
    await w.find('input[name="delta"]').setValue('-2500')
    await btn('設定餘額').trigger('click')
    await btn('增減').trigger('click')
    expect((w.find('input[name="delta"]').element as HTMLInputElement).value).toBe('')
    await w.find('input[name="delta"]').setValue('-2500')
    await submit(w)
    expect(last(w)).toEqual({ account_id: 'a6', delta: '-2500' })
  })

  it('增減模式下換成非現金帳戶，回到金額欄且不送 delta', async () => {
    const w = mountIt({ account_id: 'a6', amount: '', delta: '-100' })
    expect(w.find('input[name="delta"]').exists()).toBe(true)
    await w.find('select[name="account_id"]').setValue('a7')
    expect(w.find('.seg').exists()).toBe(false)
    expect(w.find('input[name="delta"]').exists()).toBe(false)
    await w.find('input[name="amount"]').setValue('500')
    await submit(w)
    expect(last(w)).toEqual({ account_id: 'a7', amount: '500' })
  })

  it('非現金帳戶不顯示增減', () => {
    const w = mountIt()
    expect(w.find('.seg').exists()).toBe(false)
  })

  it('locked 含 delta 時不顯示增減切換', async () => {
    const w = mountIt({ account_id: 'a6', amount: '1000', delta: '-100' }, { locked: ['account_id', 'delta'] })
    expect(w.find('.seg').exists()).toBe(false)
    await w.find('input[name="amount"]').setValue('900')
    await submit(w)
    expect(last(w)).toEqual({ account_id: 'a6', amount: '900', delta: '-100' })
  })
})

describe('locked 與 extra slot', () => {
  it('TransferForm locked 帳戶停用且送出維持原值', async () => {
    const w = mount(TransferForm, {
      props: {
        line: { from_account_id: 'a1', to_account_id: 'a3', amount_from: '100', amount_to: '100', fx_rate: null, note: '' },
        accounts,
        locked: ['from_account_id', 'to_account_id'],
      },
    })
    expect(w.find('select[name="from_account_id"]').attributes('disabled')).toBeDefined()
    expect(w.find('select[name="to_account_id"]').attributes('disabled')).toBeDefined()
    await submit(w)
    expect(last(w).from_account_id).toBe('a1')
    expect(last(w).to_account_id).toBe('a3')
  })

  it('TradeForm locked 帳戶與標的停用', async () => {
    const w = mount(TradeForm, {
      props: {
        line: { account_id: 'a4', symbol: '0050', quantity: '10', price: '150', fee: '0', tax: '0', note: '' },
        accounts,
        locked: ['account_id', 'symbol'],
      },
    })
    expect(w.find('select[name="account_id"]').attributes('disabled')).toBeDefined()
    expect(w.find('input[name="symbol"]').attributes('disabled')).toBeDefined()
    await submit(w)
    expect(last(w).account_id).toBe('a4')
    expect(last(w).symbol).toBe('0050')
  })

  it('BudgetEntryForm locked 類型停用', async () => {
    const w = mount(BudgetEntryForm, {
      props: {
        line: { budget_id: 'b2', amount: '5', kind: 'allocation', note: '' },
        budgets: [{ ...cat('b2', '生活'), kind: 'budget', currency: 'TWD' as const }],
        locked: ['kind'],
      },
    })
    expect(w.find('select[name="kind"]').attributes('disabled')).toBeDefined()
    await submit(w)
    expect(last(w).kind).toBe('allocation')
  })

  it('表單 extra slot 顯示在底部', () => {
    const slots = { extra: '<button type="button">x</button>' }
    const exp = { amount: '1', merchant: '', item: '', note: '', category_id: 'c1', tag_ids: [] }
    const ws = [
      mount(ExpenseForm, { props: { expense: exp, categories: [], tags: [] }, slots }),
      mount(IncomeForm, { props: { line: { amount: '1', category_id: 'i1', account_id: null, note: '' }, categories: [], accounts }, slots }),
      mount(BudgetEntryForm, { props: { line: { budget_id: 'b', amount: '1', kind: 'move', note: '' }, budgets: [] }, slots }),
      mount(TransferForm, { props: { line: { from_account_id: 'a1', to_account_id: 'a3', amount_from: '1', amount_to: '1', fx_rate: null, note: '' }, accounts }, slots }),
      mount(TradeForm, { props: { line: { account_id: 'a4', quantity: '1', price: '1', fee: '0', tax: '0', note: '' }, accounts }, slots }),
      mount(BalanceForm, { props: { line: { account_id: 'a1', amount: '1' }, accounts }, slots }),
    ]
    for (const w of ws) expect(w.find('.extra button').text()).toBe('x')
  })
})

describe('locked 還原與必填', () => {
  it('TradeForm locked symbol 缺值時送出仍為原值（不變成空字串）', async () => {
    const line = { account_id: 'a4', quantity: '1', price: '1', fee: '0', tax: '0', note: '' }
    const w = mount(TradeForm, { props: { line: line as never, accounts, locked: ['symbol'] } })
    await submit(w)
    expect('symbol' in last(w)).toBe(false)
  })

  it('IncomeForm 只鎖定幣別：選了台幣帳戶，送出的幣別仍維持原值 USD（鎖定覆蓋帳戶幣別）', async () => {
    const line = { amount: '1', currency: 'USD', category_id: 'i1', account_id: 'a1', note: '' }
    const w = mount(IncomeForm, {
      props: { line: line as never, categories: [cat('i1', '薪資')], accounts, locked: ['currency'] },
    })
    await w.find('input[name="note"]').setValue('n')
    await submit(w)
    expect(last(w).account_id).toBe('a1')
    expect(last(w).currency).toBe('USD')
    expect(last(w).note).toBe('n')
  })

  it('TransferForm locked amount_to 在同幣別時維持原值', async () => {
    const line = { from_account_id: 'a1', to_account_id: 'a3', amount_from: '100', amount_to: '90', fx_rate: null, note: '' }
    const w = mount(TransferForm, { props: { line, accounts, locked: ['amount_to'] } })
    await submit(w)
    expect(last(w).amount_to).toBe('90')
  })

  it('ExpenseForm locked 欄位停用且送出維持原值', async () => {
    const exp = { amount: '1', merchant: 'm', item: 'i', note: '', category_id: 'c1', tag_ids: ['t1'], budget_override_id: null }
    const w = mount(ExpenseForm, {
      props: {
        expense: exp,
        categories: [{ ...cat('c1', '餐飲'), kind: 'expense' }],
        tags: [{ ...cat('t1', '標籤'), kind: 'tag' }],
        locked: ['category_id', 'tag_ids', 'budget_override_id', 'currency'],
      },
    })
    for (const n of ['category_id', 'budget_override_id', 'currency'])
      expect(w.find(`select[name="${n}"]`).attributes('disabled')).toBeDefined()
    expect(w.find('input[type="checkbox"]').attributes('disabled')).toBeDefined()
    await submit(w)
    expect(last(w).budget_override_id).toBeNull()
    expect(last(w).tag_ids).toEqual(['t1'])
    expect('currency' in last(w)).toBe(false)
  })

  it('鎖定的必填欄位原本為空時不顯示錯誤並可送出', async () => {
    const w = mount(BalanceForm, { props: { line: { account_id: 'a1', amount: '' }, accounts, locked: ['amount'] } })
    await submit(w)
    expect(w.emitted('submit')).toBeDefined()
    expect(w.text()).not.toContain('請輸入金額')
  })
})
