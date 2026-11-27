import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ExpenseForm from './ExpenseForm.vue'

const expense = { amount: '12.5', merchant: '', item: '', note: '', category_id: 'c1', tag_ids: [] as string[] }
const categories = [
  { id: 'c1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null },
  { id: 'c2', kind: 'expense', name: '舊分類', parent_id: null, status: 'archived', merged_into: null },
]

function mountForm(e: Record<string, unknown> = expense) {
  return mount(ExpenseForm, {
    props: { expense: e as typeof expense, categories, tags: [] },
  })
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

  it('沒有日期欄位', () => {
    const w = mountForm()
    expect(w.find('input[name="occurred_on"]').exists()).toBe(false)
    expect(w.find('input[type="date"]').exists()).toBe(false)
  })
})
