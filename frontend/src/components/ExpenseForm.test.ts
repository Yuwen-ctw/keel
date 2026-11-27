import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ExpenseForm from './ExpenseForm.vue'

const expense = { amount: '12.5', merchant: '', item: '', note: '', category_id: 'c1', tag_ids: [] as string[] }
const categories = [
  { id: 'c1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null },
  { id: 'c2', kind: 'expense', name: '舊分類', parent_id: null, status: 'archived', merged_into: null },
]

const budgets = [
  { id: 'b1', kind: 'budget', name: '日常', parent_id: null, status: 'active', merged_into: null, currency: 'TWD' as const },
  { id: 'b2', kind: 'budget', name: '旅遊', parent_id: null, status: 'active', merged_into: null, currency: 'USD' as const },
  { id: 'b3', kind: 'budget', name: '舊預算', parent_id: null, status: 'archived', merged_into: null, currency: 'TWD' as const },
]

function mountForm(e: Record<string, unknown> = expense) {
  return mount(ExpenseForm, {
    props: { expense: e as typeof expense, categories, tags: [], budgets },
  })
}

const budgetOptions = (w: ReturnType<typeof mountForm>) =>
  w.find('select[name="budget_override_id"]').findAll('option').map((o) => o.text())
const submitted = async (w: ReturnType<typeof mountForm>) => {
  await w.find('form').trigger('submit')
  return w.emitted('submit')![0][0] as Record<string, unknown>
}

describe('ExpenseForm', () => {
  it('預設幣別 TWD，可改選 USD 並在 submit 帶出 currency', async () => {
    const w = mountForm()
    const sel = w.find('select[name="currency"]')
    expect((sel.element as HTMLSelectElement).value).toBe('TWD')
    expect(sel.findAll('option').map((o) => o.text())).toEqual(['TWD', 'USD'])
    await sel.setValue('USD')
    await w.find('form').trigger('submit')
    const sub = w.emitted('submit')![0][0] as { currency: string }
    expect(sub.currency).toBe('USD')
  })

  it('沿用草稿原有幣別', async () => {
    const w = mountForm({ ...expense, currency: 'USD' })
    expect((w.find('select[name="currency"]').element as HTMLSelectElement).value).toBe('USD')
  })

  it('目前使用的封存分類仍為選取狀態，送出時原樣保留', async () => {
    const w = mountForm({ ...expense, category_id: 'c2', budget_override_id: 'b1' })
    const sel = w.find('select[name="category_id"]')
    expect((sel.element as HTMLSelectElement).value).toBe('c2')
    await w.find('form').trigger('submit')
    const sub = w.emitted('submit')![0][0] as Record<string, unknown>
    expect(sub.category_id).toBe('c2')
    expect(sub.budget_override_id).toBe('b1')
  })

  it('預算選項只列同幣別、啟用中的預算', async () => {
    const w = mountForm()
    expect(budgetOptions(w)).toEqual(['依分類規則', '日常'])
    await w.find('select[name="currency"]').setValue('USD')
    expect(budgetOptions(w)).toEqual(['依分類規則', '旅遊'])
  })

  it('改幣別時清空幣別不符的預算', async () => {
    const w = mountForm()
    await w.find('select[name="budget_override_id"]').setValue('b1')
    await w.find('select[name="currency"]').setValue('USD')
    expect((await submitted(w)).budget_override_id).toBeNull()
  })

  it('選了預算時送出該預算', async () => {
    const w = mountForm()
    await w.find('select[name="budget_override_id"]').setValue('b1')
    expect((await submitted(w)).budget_override_id).toBe('b1')
  })

  it('未選預算時送出 null', async () => {
    expect((await submitted(mountForm())).budget_override_id).toBeNull()
  })

  it('原本指定的封存預算仍保留', async () => {
    const w = mountForm({ ...expense, budget_override_id: 'b3' })
    expect(budgetOptions(w)).toEqual(['依分類規則', '日常', '舊預算'])
    expect((w.find('select[name="budget_override_id"]').element as HTMLSelectElement).value).toBe('b3')
    expect((await submitted(w)).budget_override_id).toBe('b3')
  })

  it('沒有日期欄位', () => {
    const w = mountForm()
    expect(w.find('input[name="occurred_on"]').exists()).toBe(false)
    expect(w.find('input[type="date"]').exists()).toBe(false)
  })
})

describe('ExpenseForm 預算清單尚未載入', () => {
  const usdExpense = { ...expense, currency: 'USD', budget_override_id: 'b2' }

  it('載入前改幣別再改回，原本指定的預算不被清掉', async () => {
    const w = mount(ExpenseForm, {
      props: { expense: usdExpense as typeof expense, categories, tags: [], budgets: [], budgetsLoaded: false },
    })
    const sel = w.find('select[name="currency"]')
    await sel.setValue('TWD')
    await sel.setValue('USD')
    await w.setProps({ budgets, budgetsLoaded: true })
    expect((await submitted(w)).budget_override_id).toBe('b2')
  })

  it('載入後原本的預算不在可選清單（幣別不同）：清除', async () => {
    const w = mount(ExpenseForm, {
      props: { expense: usdExpense as typeof expense, categories, tags: [], budgets: [], budgetsLoaded: false },
    })
    await w.find('select[name="currency"]').setValue('TWD')
    await w.setProps({ budgets, budgetsLoaded: true })
    expect((await submitted(w)).budget_override_id).toBeNull()
  })
})
