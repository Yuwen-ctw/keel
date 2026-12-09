import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import BudgetRulesSettings from './BudgetRulesSettings.vue'
import RecurringSettings from './RecurringSettings.vue'
import InstructionsSettings from './InstructionsSettings.vue'
import { ApiError } from '../../lib/api'
import { resetCatalog } from '../../lib/catalog'
import { btn, field, fieldError, hasBtn, setVal } from './testHelpers'

let w: VueWrapper
const writes = () => apiMock.mock.calls.filter((c) => c[0] !== 'GET')

beforeEach(() => {
  apiMock.mockReset()
  resetCatalog()
})
afterEach(() => {
  w.unmount()
  document.body.innerHTML = ''
})

describe('BudgetRulesSettings', () => {
  it('列出規則並以選定的消費類型、預算、生效日新增', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path === '/v1/budget-rules')
        return { items: [{ id: 'r1', expense_category_id: 'e1', budget_id: 'b1', effective_from: '2026-01-01', created_at: '' }] }
      if (path.startsWith('/v1/categories?kind=expense'))
        return { items: [{ id: 'e1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null }] }
      if (path.startsWith('/v1/categories?kind=budget'))
        return { items: [{ id: 'b1', kind: 'budget', name: '生活', parent_id: null, status: 'active', merged_into: null }] }
      return { items: [] }
    })
    w = mount(BudgetRulesSettings, { attachTo: document.body })
    await flushPromises()
    expect(w.text()).toContain('餐飲')
    expect(w.text()).toContain('生活')
    expect(w.text()).toContain('2026-01-01')
    await w.find('[data-testid="add-rule"]').trigger('click')
    await setVal(field('消費類型'), 'e1')
    await setVal(field('預算'), 'b1')
    await setVal(field('生效日'), '2026-12-01')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0]).toEqual([
      'POST',
      '/v1/budget-rules',
      { expense_category_id: 'e1', budget_id: 'b1', effective_from: '2026-12-01' },
    ])
  })
})

describe('BudgetRulesSettings 必選欄位', () => {
  it('未選消費類型與預算就送出：欄位下方顯示錯誤，不呼叫 API', async () => {
    apiMock.mockImplementation(async () => ({ items: [] }))
    w = mount(BudgetRulesSettings, { attachTo: document.body })
    await flushPromises()
    await w.find('[data-testid="add-rule"]').trigger('click')
    btn('建立').click()
    await flushPromises()
    expect(fieldError('消費類型')).toBe('請選擇消費類型')
    expect(fieldError('預算')).toBe('請選擇預算')
    expect(writes()).toHaveLength(0)
  })
})

describe('RecurringSettings', () => {
  const tpl = {
    id: 't1', name: '房租', event_kind: 'general',
    payload: { finance: { expenses: [{ amount: '20000', merchant: '', item: '', note: '', category_id: null, tag_ids: [], budget_override_id: null }] } },
    every_months: 1, day_of_month: 5, next_on: '2026-12-05', status: 'active',
  }
  let items: unknown[]
  function setup(list: unknown[] = [tpl], put?: () => void) {
    items = list
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path === '/v1/recurring') return { items }
      if (m === 'PUT') put?.()
      return {}
    })
    w = mount(RecurringSettings, { attachTo: document.body })
  }
  async function openRow() {
    await flushPromises()
    await w.find('[data-testid="template-row"]').trigger('click')
    await flushPromises()
  }
  const putBody = () => writes().find((c) => c[0] === 'PUT')![2]

  it('列表：週期文字、狀態、沒有新增按鈕', async () => {
    setup([tpl, { ...tpl, id: 't2', name: '保險', every_months: 3, day_of_month: 10, status: 'paused' }])
    await flushPromises()
    expect(w.text()).toContain('每月 5 號')
    expect(w.text()).toContain('每 3 個月 10 號')
    expect(w.text()).toContain('啟用中')
    expect(w.text()).toContain('已暫停')
    expect(w.find('[data-testid="add-template"]').exists()).toBe(false)
  })
  it('無法產生草稿的範本在該列顯示原因', async () => {
    setup([{ ...tpl, problem: { field: 'finance.expenses[0].category_id', message: '分類已封存' } }, { ...tpl, id: 't2', name: '保險', problem: null }])
    await flushPromises()
    const rows = w.findAll('li')
    expect(rows[0].find('[data-testid="template-problem"]').text()).toBe('分類已封存')
    expect(rows[1].find('[data-testid="template-problem"]').exists()).toBe(false)
  })
  it('空列表顯示建立說明', async () => {
    setup([])
    await flushPromises()
    expect(w.text()).toContain('在草稿卡片上按「存成範本」建立')
  })
  it('修改內容：PUT 整份範本，只換 payload.finance', async () => {
    setup()
    await openRow()
    btn('修改內容').click()
    await flushPromises()
    const amount = document.body.querySelector('input[name="amount"]') as HTMLInputElement
    await setVal(amount, '12000')
    ;(document.body.querySelector('form') as HTMLFormElement).dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    const body = putBody() as any
    expect(writes()[0][1]).toBe('/v1/recurring/t1')
    expect(body.payload.finance.expenses[0].amount).toBe('12000')
    expect(body).toMatchObject({ name: '房租', event_kind: 'general', every_months: 1, day_of_month: 5, next_on: '2026-12-05', status: 'active' })
  })
  it('修改內容：後端欄位錯誤顯示在金額欄', async () => {
    setup()
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path === '/v1/recurring') return { items }
      if (m === 'PUT') throw new ApiError(400, 'invalid', '金額不得為 0', 'expenses[0].amount')
      return {}
    })
    await openRow()
    btn('修改內容').click()
    await flushPromises()
    const amount = document.body.querySelector('input[name="amount"]') as HTMLInputElement
    await setVal(amount, '0')
    ;(document.body.querySelector('form') as HTMLFormElement).dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    expect(document.body.textContent).toContain('金額不得為 0')
  })
  it('修改設定：改每月幾號，payload 不變', async () => {
    setup()
    await openRow()
    btn('修改設定').click()
    await flushPromises()
    await setVal(field('每月幾號'), '10')
    btn('儲存').click()
    await flushPromises()
    expect(putBody()).toEqual({
      name: '房租', event_kind: 'general', payload: tpl.payload, every_months: 1, day_of_month: 10, next_on: '2026-12-05', status: 'active',
    })
  })
  it('暫停：PUT status 為 paused', async () => {
    setup()
    await openRow()
    btn('暫停').click()
    await flushPromises()
    expect(putBody()).toMatchObject({ status: 'paused', name: '房租' })
  })
  it('暫停請求中：按鈕停用並顯示「處理中…」，其他操作也停用；失敗後恢復並顯示錯誤', async () => {
    let reject!: (e: unknown) => void
    items = [tpl]
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path === '/v1/recurring') return { items }
      if (m === 'PUT') return new Promise((_, rej) => (reject = rej))
      return {}
    })
    w = mount(RecurringSettings, { attachTo: document.body })
    await openRow()
    btn('暫停').click()
    await flushPromises()
    expect(btn('處理中…').disabled).toBe(true)
    expect(btn('修改設定').disabled).toBe(true)
    expect(btn('刪除').disabled).toBe(true)
    reject(new ApiError(500, 'internal', '伺服器錯誤'))
    await flushPromises()
    expect(btn('暫停').disabled).toBe(false)
    expect(btn('修改設定').disabled).toBe(false)
    expect(document.body.textContent).toContain('伺服器錯誤')
  })
  it('刪除：確認後呼叫 DELETE 並重新載入', async () => {
    setup()
    await openRow()
    btn('刪除').click()
    await flushPromises()
    expect(document.body.textContent).toContain('刪除這個範本？')
    expect(document.body.textContent).toContain('已產生的草稿不受影響。')
    const before = apiMock.mock.calls.filter((c) => c[0] === 'GET').length
    btn('確認刪除').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['DELETE', '/v1/recurring/t1'])
    expect(apiMock.mock.calls.filter((c) => c[0] === 'GET').length).toBe(before + 1)
  })
  it('預算異動的 currency 為空字串時，依預算分類幣別顯示 US$', async () => {
    const entry = { budget_id: 'b1', amount: '50', kind: 'allocation', note: '', currency: '' }
    items = [{ ...tpl, payload: { finance: { budget_entries: [entry] } } }]
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path === '/v1/recurring') return { items }
      if (path.startsWith('/v1/categories?kind=budget'))
        return { items: [{ id: 'b1', kind: 'budget', name: '美股', parent_id: null, status: 'active', merged_into: null, currency: 'USD' }] }
      return { items: [] }
    })
    w = mount(RecurringSettings, { attachTo: document.body })
    await openRow()
    expect(document.body.querySelector('.amount')?.textContent).toBe('US$50')
  })
  it('payload 沒有可編輯明細：不顯示修改內容', async () => {
    setup([{ ...tpl, payload: { finance: {} } }])
    await openRow()
    expect(hasBtn('修改內容')).toBe(false)
    expect(hasBtn('修改設定')).toBe(true)
  })
  it('刪除回 not_found：關閉 Sheet 並重新載入列表', async () => {
    setup()
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path === '/v1/recurring') return { items }
      if (m === 'DELETE') throw new ApiError(404, 'not_found', '找不到範本')
      return {}
    })
    await openRow()
    btn('刪除').click()
    await flushPromises()
    const before = apiMock.mock.calls.filter((c) => c[0] === 'GET').length
    btn('確認刪除').click()
    await flushPromises()
    expect(apiMock.mock.calls.filter((c) => c[0] === 'GET').length).toBe(before + 1)
    expect(document.body.textContent).not.toContain('刪除這個範本？')
    expect(document.body.textContent).not.toContain('找不到範本')
    expect(hasBtn('修改設定')).toBe(false)
  })
  it('含扣款快照的範本可以修改內容', async () => {
    const finance = { ...tpl.payload.finance, balances: [{ account_id: 'c1', amount: '0', delta: '-20000' }] }
    setup([{ ...tpl, payload: { finance } }])
    await openRow()
    expect(hasBtn('修改內容')).toBe(true)
    const text = document.body.textContent ?? ''
    // 範本以卡片的項目列呈現，扣款餘額只顯示增減
    expect([...document.body.querySelectorAll('.label')].map((e) => e.textContent)).toEqual(['支出', '餘額'])
    expect(text).toContain('−20,000')
    expect(text).not.toContain('無 →')
  })
  it('含一般快照的範本不能修改內容', async () => {
    const finance = { ...tpl.payload.finance, balances: [{ account_id: 'c1', amount: '100' }] }
    setup([{ ...tpl, payload: { finance } }])
    await openRow()
    expect(hasBtn('修改內容')).toBe(false)
  })
  it('含餘額的範本：沒有修改內容，仍可暫停與刪除', async () => {
    setup([{ ...tpl, payload: { finance: { balances: [{ account_id: 'a1', amount: '100' }] } } }])
    await openRow()
    expect(hasBtn('修改內容')).toBe(false)
    expect(hasBtn('暫停')).toBe(true)
    expect(hasBtn('刪除')).toBe(true)
  })
})

describe('InstructionsSettings', () => {
  it('列出、新增，後端錯誤照原文顯示，可封存', async () => {
    let failCreate = false
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path.startsWith('/v1/instructions'))
        return { items: [{ id: 'n1', text: '<b>報表以台幣</b>', status: 'active', updated_at: '' }] }
      if (m === 'POST' && failCreate) throw new ApiError(422, 'invalid', '啟用中的分析指示最多 50 條', 'text')
      return {}
    })
    w = mount(InstructionsSettings, { attachTo: document.body })
    await flushPromises()
    expect(w.text()).toContain('<b>報表以台幣</b>')
    expect(w.find('b').exists()).toBe(false)
    await w.find('[data-testid="add-instruction"]').trigger('click')
    await setVal(field('指示內容'), '回答簡短')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['POST', '/v1/instructions', { text: '回答簡短' }])
    failCreate = true
    await w.find('[data-testid="add-instruction"]').trigger('click')
    await setVal(field('指示內容'), '再一條')
    btn('建立').click()
    await flushPromises()
    expect(fieldError('指示內容')).toBe('啟用中的分析指示最多 50 條')
    document.body.querySelector<HTMLButtonElement>('[aria-label="關閉"]')!.click()
    await flushPromises()
    expect(hasBtn('建立')).toBe(false)
    await w.find('[data-testid="archive-instruction"]').trigger('click')
    await flushPromises()
    expect(writes().at(-1)).toEqual(['PATCH', '/v1/instructions/n1', { status: 'archived' }])
  })
})
