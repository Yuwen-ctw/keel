import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import RecurringSettings from './RecurringSettings.vue'
import { ApiError } from '../../lib/api'
import { resetCatalog } from '../../lib/catalog'

// 週期性範本的「修改內容」：以修改彈窗的範本模式編輯，儲存時 PUT 整份範本

const exp = (amount: string, over: Record<string, unknown> = {}) => ({
  amount, currency: 'TWD', merchant: '房東', item: '', note: '', category_id: 'cat1', tag_ids: [], budget_override_id: null, ...over,
})
const deduct = (delta: string, account_id = 'c1') => ({ account_id, amount: '0', delta })
const tpl = (finance: Record<string, unknown>) => ({
  id: 't1', name: '房租', event_kind: 'general', payload: { finance },
  every_months: 1, day_of_month: 5, next_on: '2026-12-05', status: 'active',
})

let w: VueWrapper
let items: unknown[]
type PutHandler = (body: unknown) => unknown
const ACCOUNTS = [
  { id: 'c1', name: '錢包', currency: 'TWD', status: 'active', type: 'cash' },
  { id: 'c2', name: '撲滿', currency: 'TWD', status: 'active', type: 'cash' },
  { id: 'b1', name: '玉山', currency: 'TWD', status: 'active', type: 'bank' },
]
function setup(list: unknown[], put: PutHandler = () => ({}), accounts: () => unknown = () => ({ items: ACCOUNTS })) {
  items = list
  apiMock.mockImplementation(async (m: string, path: string, body?: unknown) => {
    if (m === 'GET' && path === '/v1/recurring') return { items }
    if (m === 'PUT' && path === '/v1/recurring/t1') return put(body)
    if (path.startsWith('/v1/categories?kind=expense'))
      return { items: [{ id: 'cat1', kind: 'expense', name: '居住', parent_id: null, status: 'active', merged_into: null }] }
    if (path.startsWith('/v1/categories?kind=income'))
      return { items: [{ id: 'inc1', kind: 'income', name: '薪資', parent_id: null, status: 'active', merged_into: null }] }
    if (path.startsWith('/v1/categories')) return { items: [] }
    if (path.startsWith('/v1/accounts')) return accounts()
    throw new Error('unexpected ' + m + ' ' + path)
  })
  w = mount(RecurringSettings, { attachTo: document.body })
}

const $ = <T extends Element = HTMLElement>(sel: string) => document.body.querySelector<T>(sel)
const $$ = <T extends Element = HTMLElement>(sel: string) => [...document.body.querySelectorAll<T>(sel)]
const button = (text: string) => $$<HTMLButtonElement>('button').find((b) => b.textContent?.trim() === text)
const click = async (el: HTMLElement | undefined | null) => {
  el!.click()
  await flushPromises()
}
const tabs = () => $$<HTMLButtonElement>('[role="tab"]')
const sheetInput = (name: string) => $<HTMLInputElement>(`.panel.full [name="${name}"]`)
const setInput = async (name: string, value: string) => {
  const el = sheetInput(name)!
  el.value = value
  el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? 'change' : 'input'))
  await flushPromises()
}
const saveButton = () => $$<HTMLButtonElement>('.panel.full .sheet-foot button').at(-1)!
const puts = () => apiMock.mock.calls.filter((c) => c[0] === 'PUT')
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const putBody = () => puts()[0][2] as any

async function openContent() {
  await flushPromises()
  await w.find('[data-testid="template-row"]').trigger('click')
  await flushPromises()
  await click(button('修改內容'))
}

beforeEach(() => {
  apiMock.mockReset()
  resetCatalog()
})
afterEach(() => {
  w.unmount()
  document.body.innerHTML = ''
})

describe('RecurringSettings 修改內容（範本模式）', () => {
  it('one expense with deduct account shows single tab and saves delta = -amount', async () => {
    setup([tpl({ expenses: [exp('20000')], balances: [deduct('-20000')] })])
    await openContent()
    expect($('[role="dialog"][aria-label="修改內容"]')).not.toBeNull()
    expect(tabs()).toHaveLength(1)
    expect(tabs()[0].getAttribute('aria-label')).toBe('第 1 項 支出 房東')
    expect(sheetInput('occurred_on')).toBeNull()
    expect(sheetInput('deduct_account')!.value).toBe('c1')
    await setInput('amount', '25000')
    expect(saveButton().textContent?.trim()).toBe('儲存 1 項變更')
    await click(saveButton())
    expect(puts()).toHaveLength(1)
    expect(puts()[0][1]).toBe('/v1/recurring/t1')
    const body = putBody()
    expect(body).toMatchObject({ name: '房租', event_kind: 'general', every_months: 1, day_of_month: 5, next_on: '2026-12-05', status: 'active' })
    expect(body.payload.finance.expenses).toHaveLength(1)
    expect(body.payload.finance.expenses[0].amount).toBe('25000')
    expect(body.payload.finance.balances).toEqual([{ account_id: 'c1', delta: '-25000' }])
    // 儲存後關閉彈窗並重新讀取列表
    expect($('.panel.full')).toBeNull()
    expect(apiMock.mock.calls.filter((c) => c[0] === 'GET' && c[1] === '/v1/recurring')).toHaveLength(2)
  })

  it('adding income reveals deduction as balance item', async () => {
    setup([tpl({ expenses: [exp('20000')], balances: [deduct('-20000')] })])
    await openContent()
    await setInput('amount', '25000')
    await click($('button.plus'))
    await click(button('收入'))
    expect(tabs().map((t) => t.getAttribute('aria-label')?.split(' ')[3])).toEqual(['支出', '收入', '餘額'])
    // 扣款欄位隱藏，扣款餘額成為一般的餘額項目，增減跟著支出金額
    await click(tabs()[0])
    expect(sheetInput('deduct_account')).toBeNull()
    await click(tabs()[2])
    expect(sheetInput('delta')!.value).toBe('-25000')
    // 移除收入：條件再次成立，餘額回到扣款欄位
    await click(tabs()[1])
    await click(button('移除這一項'))
    expect(tabs()).toHaveLength(1)
    expect(sheetInput('deduct_account')!.value).toBe('c1')
    await click($('button.plus'))
    await click(button('收入'))
    await setInput('amount', '1000')
    await click(saveButton())
    const f = putBody().payload.finance
    expect(f.expenses[0].amount).toBe('25000')
    expect(f.incomes[0].amount).toBe('1000')
    expect(f.balances).toHaveLength(1)
    expect(f.balances[0]).toMatchObject({ account_id: 'c1', delta: '-25000' })
  })

  it('balances[0] error goes to deduct field', async () => {
    setup([tpl({ expenses: [exp('20000')], balances: [deduct('-20000')] })], () => {
      throw new ApiError(400, 'invalid', '帳戶已停用', 'finance.balances[0].account_id')
    })
    await openContent()
    await setInput('amount', '25000')
    await click(saveButton())
    const sel = sheetInput('deduct_account')!
    expect(sel.getAttribute('aria-invalid')).toBe('true')
    expect(sel.closest('.field')!.textContent).toContain('帳戶已停用')
    // 不在表單上方重複顯示
    expect($$('.panel.full .err.top')).toHaveLength(0)
    expect(tabs()[0].querySelector('[data-testid="dot-error"]')).not.toBeNull()
    // 改扣款帳戶後錯誤清除
    await setInput('deduct_account', 'c2')
    expect(sheetInput('deduct_account')!.getAttribute('aria-invalid')).toBe('false')
  })

  it('清除扣款帳戶時移除扣款餘額', async () => {
    setup([tpl({ expenses: [exp('20000')], balances: [deduct('-20000')] })])
    await openContent()
    await setInput('deduct_account', '')
    expect(saveButton().textContent?.trim()).toBe('儲存 1 項變更')
    await click(saveButton())
    expect(putBody().payload.finance.balances).toBeUndefined()
    expect(putBody().payload.finance.expenses[0].amount).toBe('20000')
  })

  it('原本沒有扣款：選帳戶後依支出金額產生扣款餘額', async () => {
    setup([tpl({ expenses: [exp('20000')] })])
    await openContent()
    expect(sheetInput('deduct_account')!.value).toBe('')
    await setInput('deduct_account', 'c2')
    expect(tabs()).toHaveLength(1)
    await click(saveButton())
    expect(putBody().payload.finance.balances).toEqual([{ account_id: 'c2', delta: '-20000' }])
  })

  it('多筆支出時不顯示扣款帳戶，扣款餘額是一般的餘額項目', async () => {
    setup([tpl({ expenses: [exp('20000'), exp('500', { merchant: '管理費' })], balances: [deduct('-20500')] })])
    await openContent()
    expect(tabs()).toHaveLength(3)
    expect(sheetInput('deduct_account')).toBeNull()
  })

  it('兩筆扣款餘額時不顯示扣款帳戶，修改支出不改動餘額', async () => {
    const balances = [deduct('-20000'), deduct('-30', 'c2')]
    setup([tpl({ expenses: [exp('20000')], balances })])
    await openContent()
    expect(tabs()).toHaveLength(3)
    expect(sheetInput('deduct_account')).toBeNull()
    await setInput('amount', '25000')
    await click(saveButton())
    expect(putBody().payload.finance.balances).toEqual(balances)
    expect(putBody().payload.finance.expenses[0].amount).toBe('25000')
  })

  it('後端欄位錯誤顯示在金額欄', async () => {
    setup([tpl({ expenses: [exp('20000')] })], () => {
      throw new ApiError(400, 'invalid', '金額不得為 0', 'expenses[0].amount')
    })
    await openContent()
    await setInput('amount', '0')
    await click(saveButton())
    expect(sheetInput('amount')!.getAttribute('aria-invalid')).toBe('true')
    expect(document.body.textContent).toContain('金額不得為 0')
    expect($('.panel.full')).not.toBeNull()
  })

  it('只有一項時無法移除（扣款餘額不算項目）', async () => {
    setup([tpl({ expenses: [exp('20000')], balances: [deduct('-20000')] })])
    await openContent()
    const remove = button('移除這一項')!
    expect(remove.disabled).toBe(true)
    // 即使按鈕失效仍被觸發，也不移除支出
    remove.disabled = false
    await click(remove)
    expect(tabs()).toHaveLength(1)
    expect(saveButton().disabled).toBe(true)
  })

  it('原本有兩筆扣款餘額，移除其中一筆後：另一筆仍是一般的餘額項目，增減不被改寫', async () => {
    setup([tpl({ expenses: [exp('20000')], balances: [deduct('-20000'), deduct('-30', 'c2')] })])
    await openContent()
    expect(tabs()).toHaveLength(3)
    await click(tabs()[1])
    await click(button('移除這一項'))
    expect(tabs().map((t) => t.getAttribute('aria-label'))).toEqual(['第 1 項 支出 房東', '第 2 項 餘額 撲滿'])
    expect(sheetInput('deduct_account')).toBeNull()
    await click(saveButton())
    expect(putBody().payload.finance.balances).toEqual([deduct('-30', 'c2')])
  })

  it('新增的增減餘額是一般項目：不被當成扣款隱藏，送出自己的增減', async () => {
    setup([tpl({ expenses: [exp('20000')] })])
    await openContent()
    await click($('button.plus'))
    await click(button('餘額'))
    expect(tabs()).toHaveLength(2)
    await setInput('account_id', 'c2')
    await click(button('增減'))
    await setInput('delta', '500')
    expect(tabs()).toHaveLength(2)
    await click(tabs()[0])
    expect(sheetInput('deduct_account')).toBeNull()
    await click(saveButton())
    expect(putBody().payload.finance.balances).toEqual([{ account_id: 'c2', amount: '', delta: '500' }])
  })

  it('帳戶清單載入中：扣款選單顯示「…」，不顯示「不扣款」', async () => {
    setup([tpl({ expenses: [exp('20000')], balances: [deduct('-20000')] })], () => ({}), () => new Promise(() => {}))
    await openContent()
    const sel = sheetInput('deduct_account') as unknown as HTMLSelectElement
    expect(sel.value).toBe('c1')
    expect(sel.selectedOptions[0].textContent?.trim()).toBe('…')
    expect(sel.selectedOptions[0].disabled).toBe(true)
  })

  it('扣款帳戶不在選項中（非現金帳戶）：顯示帳戶名稱並停用該選項', async () => {
    setup([tpl({ expenses: [exp('20000')], balances: [deduct('-20000', 'b1')] })])
    await openContent()
    const sel = sheetInput('deduct_account') as unknown as HTMLSelectElement
    expect(sel.value).toBe('b1')
    expect(sel.selectedOptions[0].textContent?.trim()).toBe('玉山')
    expect(sel.selectedOptions[0].disabled).toBe(true)
  })

  it('開啟修改彈窗時收起詳細 Sheet，關閉後回到詳細檢視', async () => {
    setup([tpl({ expenses: [exp('20000')], balances: [deduct('-20000')] })])
    await openContent()
    expect($$('[data-testid="sheet-backdrop"]')).toHaveLength(1)
    await click(button('取消'))
    expect($$('[data-testid="sheet-backdrop"]')).toHaveLength(1)
    expect($('.panel.full')).toBeNull()
    expect(button('修改內容')).toBeDefined()
    await click(button('修改內容'))
    await setInput('amount', '25000')
    await click(saveButton())
    expect($('.panel.full')).toBeNull()
    expect(button('修改內容')).toBeDefined()
  })

  it('範本的餘額項目以帶正負號的增減顯示，不是 0', async () => {
    setup([tpl({ expenses: [exp('20000'), exp('500', { merchant: '管理費' })], balances: [deduct('-180')] })])
    await flushPromises()
    await w.find('[data-testid="template-row"]').trigger('click')
    await flushPromises()
    const amounts = $$('.amount').map((e) => e.textContent?.trim())
    expect(amounts[2]).toBe('−180')
    expect(amounts).not.toContain('0')
  })
})
