import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import FinanceAmendEditor from './FinanceAmendEditor.vue'
import ExpenseForm from './ExpenseForm.vue'
import IncomeForm from './IncomeForm.vue'
import BudgetEntryForm from './BudgetEntryForm.vue'
import TransferForm from './TransferForm.vue'
import TradeForm from './TradeForm.vue'
import BalanceForm from './BalanceForm.vue'
import { ApiError } from '../lib/api'
import { resetCatalog } from '../lib/catalog'
import type { Amendment } from '../lib/amendmentEdit'

function route() {
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/v1/categories?kind=expense'))
      return { items: [{ id: 'cat1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null }] }
    if (path.startsWith('/v1/categories?kind=tag'))
      return { items: [{ id: 't1', kind: 'tag', name: '早餐', parent_id: null, status: 'active', merged_into: null }] }
    if (path.startsWith('/v1/categories?kind=income'))
      return { items: [{ id: 'inc1', kind: 'income', name: '薪資', parent_id: null, status: 'active', merged_into: null }] }
    if (path.startsWith('/v1/categories?kind=budget'))
      return {
        items: [
          { id: 'b1', kind: 'budget', name: '日常', parent_id: null, status: 'active', merged_into: null, currency: 'TWD' },
          { id: 'b2', kind: 'budget', name: '生活', parent_id: null, status: 'active', merged_into: null },
          { id: 'b3', kind: 'budget', name: '美股', parent_id: null, status: 'active', merged_into: null, currency: 'USD' },
        ],
      }
    if (path.startsWith('/v1/categories')) return { items: [] }
    if (path.startsWith('/v1/accounts'))
      return {
        items: [
          { id: 'a1', name: '玉山', currency: 'TWD', status: 'active', type: 'bank' },
          { id: 'a2', name: '國泰', currency: 'TWD', status: 'active', type: 'bank' },
          { id: 'a3', name: '美股帳戶', currency: 'USD', status: 'active', type: 'brokerage' },
        ],
      }
    throw new Error('unexpected ' + path)
  })
}

const expenseAmend = (): Amendment => ({
  target: 'expense_line',
  target_id: 'x',
  action: 'update',
  set: { amount: '120' },
  current: { amount: '100', currency: 'TWD', merchant: '麥當勞', item: '午餐', note: '', category_id: 'cat1', tag_ids: [], budget_override_id: null, voided_at: null },
})

const samples: [string, Amendment, unknown][] = [
  ['expense_line', expenseAmend(), ExpenseForm],
  [
    'income_line',
    { target: 'income_line', target_id: 'x', action: 'update', set: { amount: '2' }, current: { amount: '1', currency: 'TWD', category_id: 'inc1', account_id: 'a1', note: '', basket_account_id: null, voided_at: null } },
    IncomeForm,
  ],
  [
    'budget_entry',
    { target: 'budget_entry', target_id: 'x', action: 'update', set: { amount: '2' }, current: { budget_id: 'b1', kind: 'allocation', amount: '1', note: '', voided_at: null } },
    BudgetEntryForm,
  ],
  [
    'transfer',
    {
      target: 'transfer',
      target_id: 'x',
      action: 'update',
      set: { amount_from: '2' },
      current: { from_account_id: 'a1', to_account_id: 'a2', amount_from: '1', amount_to: '1', fx_rate: null, note: '', voided_at: null },
    },
    TransferForm,
  ],
  [
    'investment_trade',
    {
      target: 'investment_trade',
      target_id: 'x',
      action: 'update',
      set: { quantity: '2' },
      current: { account_id: 'a3', symbol: 'VT', quantity: '1', price: '100', fee: '0', tax: '0', note: '', voided_at: null },
    },
    TradeForm,
  ],
  [
    'balance_snapshot',
    { target: 'balance_snapshot', target_id: 'x', action: 'update', set: { amount: '2' }, current: { account_id: 'a1', amount: '1', voided_at: null } },
    BalanceForm,
  ],
]

async function mountEditor(props: Record<string, unknown> = {}) {
  const w = mount(FinanceAmendEditor, {
    props: {
      amendment: expenseAmend(),
      count: 2,
      index: 0,
      busy: false,
      error: null,
      removed: false,
      describe: (j: number) => (j === 1 ? '支出' : null),
      ...props,
    },
  })
  await flushPromises()
  return w
}
const btn = (w: Awaited<ReturnType<typeof mountEditor>>, t: string) => w.findAll('button').find((b) => b.text() === t)
const setVal = async (w: Awaited<ReturnType<typeof mountEditor>>, name: string, v: string) => {
  await w.find(`[name="${name}"]`).setValue(v)
}

describe('FinanceAmendEditor', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    route()
  })

  it.each(samples)('%s 顯示對應表單', async (_n, amendment, form) => {
    const w = await mountEditor({ amendment })
    expect(w.findComponent(form as never).exists()).toBe(true)
  })

  it('鎖定欄位停用：轉帳帳戶、交易帳戶與代號、餘額帳戶、預算類型', async () => {
    const dis = async (i: number, names: string[]) => {
      const w = await mountEditor({ amendment: samples[i][1] })
      for (const n of names) expect((w.find(`[name="${n}"]`).element as HTMLInputElement).disabled, n).toBe(true)
    }
    await dis(2, ['kind'])
    await dis(3, ['from_account_id', 'to_account_id'])
    await dis(4, ['account_id', 'symbol'])
    await dis(5, ['account_id'])
  })

  it('餘額與交易顯示帳戶與帳戶幣別', async () => {
    const bal = await mountEditor({ amendment: samples[5][1] })
    expect((bal.find('[name="account_id"]').element as HTMLSelectElement).selectedOptions[0].textContent).toBe('玉山')
    expect(bal.text()).toContain('金額（TWD）')
    const tr = await mountEditor({ amendment: samples[4][1] })
    expect((tr.find('[name="account_id"]').element as HTMLSelectElement).selectedOptions[0].textContent).toBe('美股帳戶')
    expect((tr.find('[name="symbol"]').element as HTMLInputElement).value).toBe('VT')
    for (const l of ['價格（USD）', '手續費（USD）', '稅（USD）']) expect(tr.text()).toContain(l)
  })

  it('作廢項目的欄位錯誤（set.<欄位>）顯示在面板上方', async () => {
    const w = await mountEditor({
      amendment: { target: 'expense_line', target_id: 'y', action: 'void', set: {}, current: { amount: '60', merchant: '便利商店' } },
      error: new ApiError(422, 'invalid', '金額不正確', 'amendments[0].set.amount'),
    })
    expect(w.find('.editor > .err').text()).toBe('金額不正確')
  })

  it('初始值為 current 套上 set', async () => {
    const w = await mountEditor()
    expect((w.find('[name="amount"]').element as HTMLInputElement).value).toBe('120')
  })

  it('改回與 current 相同後送出：不觸發 save，顯示「與目前內容相同」', async () => {
    const w = await mountEditor()
    await setVal(w, 'amount', '100')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(w.emitted('save')).toBeUndefined()
    expect(w.text()).toContain('與目前內容相同')
  })

  it('改金額後送出：save 只含差異欄位', async () => {
    const w = await mountEditor()
    await setVal(w, 'amount', '130')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(w.emitted('save')![0]).toEqual([{ amount: '130' }])
  })

  it('void 項目：不顯示表單，只顯示內容、取消與移除這一項', async () => {
    const w = await mountEditor({
      amendment: { target: 'expense_line', target_id: 'y', action: 'void', set: {}, current: { amount: '60', merchant: '便利商店' } },
    })
    expect(w.find('form').exists()).toBe(false)
    expect(w.text()).toContain('便利商店')
    expect(btn(w, '取消')).toBeTruthy()
    expect(btn(w, '移除這一項')).toBeTruthy()
  })

  it('count 為 1 沒有「移除這一項」', async () => {
    const w = await mountEditor({ count: 1 })
    expect(btn(w, '移除這一項')).toBeUndefined()
  })

  it('移除這一項：出現確定移除與取消，確定後觸發 remove', async () => {
    const w = await mountEditor()
    await btn(w, '移除這一項')!.trigger('click')
    expect(btn(w, '確定移除')).toBeTruthy()
    expect(w.emitted('remove')).toBeUndefined()
    await btn(w, '確定移除')!.trigger('click')
    expect(w.emitted('remove')).toHaveLength(1)
  })

  it('void 項目移除：確定後觸發 remove', async () => {
    const w = await mountEditor({
      amendment: { target: 'expense_line', target_id: 'y', action: 'void', set: {}, current: { amount: '60' } },
    })
    await btn(w, '移除這一項')!.trigger('click')
    await btn(w, '確定移除')!.trigger('click')
    expect(w.emitted('remove')).toHaveLength(1)
  })

  it('錯誤：本項欄位顯示在金額欄下，其他項顯示在上方並標明項次', async () => {
    const own = await mountEditor({ error: new ApiError(422, 'invalid', '金額不正確', 'amendments[0].set.amount') })
    expect(own.find('[name="amount"]').element.closest('.field')!.textContent).toContain('金額不正確')
    const other = await mountEditor({ error: new ApiError(422, 'invalid', '目標不存在', 'amendments[1]') })
    expect(other.text()).toContain('第 2 項（支出）：目標不存在')
    const plain = await mountEditor({ error: new ApiError(422, 'invalid', '目標不存在', 'amendments[1]'), describe: () => null })
    expect(plain.text()).toContain('第 2 項：目標不存在')
  })

  it('set.tag_ids[0] 顯示在標籤下；不在表單上的欄位（income 的 basket_account_id）顯示在上方', async () => {
    const tag = await mountEditor({ error: new ApiError(422, 'invalid', '標籤不存在', 'amendments[0].set.tag_ids[0]') })
    expect(tag.find('form').text()).toContain('標籤不存在')
    expect(tag.find('.editor > .err').exists()).toBe(false)
    const inc = await mountEditor({ amendment: samples[1][1], error: new ApiError(422, 'invalid', '配息帳戶不可用', 'amendments[0].set.basket_account_id') })
    expect(inc.find('.editor > .err').text()).toBe('配息帳戶不可用')
  })

  it('確認移除時只有一組確定移除與取消可見，且取消後回到表單', async () => {
    const w = await mountEditor()
    await btn(w, '移除這一項')!.trigger('click')
    expect(w.findAll('button').filter((b) => b.text() === '確定移除')).toHaveLength(1)
    expect((w.find('form').element.parentElement as HTMLElement).style.display).toBe('none')
    await w.find('.confirm-row').findAll('button').find((b) => b.text() === '取消')!.trigger('click')
    expect(w.find('.confirm-row').exists()).toBe(false)
    expect((w.find('form').element.parentElement as HTMLElement).style.display).not.toBe('none')
    expect(btn(w, '移除這一項')).toBeTruthy()
  })

  it('目前預算不在清單時不過濾預算選單', async () => {
    const amendment = { ...(samples[2][1] as Amendment), current: { budget_id: 'gone', kind: 'allocate', amount: '1', note: '' } }
    const w = await mountEditor({ amendment })
    expect(w.findAll('[name="budget_id"] option').map((o) => o.text())).toContain('美股')
  })

  it('busy：按鈕停用', async () => {
    const w = await mountEditor({ busy: true })
    for (const b of w.findAll('button')) expect(b.attributes('disabled'), b.text()).toBeDefined()
  })

  it('budget_entry 的預算選單只列與目前預算同幣別者', async () => {
    const w = await mountEditor({ amendment: samples[2][1] })
    const opts = w.findAll('[name="budget_id"] option').map((o) => o.text())
    expect(opts).toContain('日常')
    expect(opts).toContain('生活')
    expect(opts).not.toContain('美股')
  })
})
