import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import BudgetRulesSettings from './BudgetRulesSettings.vue'
import InstrumentsSettings from './InstrumentsSettings.vue'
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

describe('InstrumentsSettings', () => {
  it('列出標的並新增、封存', async () => {
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path === '/v1/instruments')
        return { items: [{ id: 'i1', symbol: '0050', market: 'TW', currency: 'TWD', asset_class: 'equity', name: '元大台灣50', status: 'active' }] }
      return {}
    })
    w = mount(InstrumentsSettings, { attachTo: document.body })
    await flushPromises()
    expect(w.text()).toContain('0050')
    expect(w.text()).toContain('使用中')
    await w.find('[data-testid="add-instrument"]').trigger('click')
    await setVal(field('代號'), 'VT')
    await setVal(field('市場'), 'US')
    await setVal(field('類型'), 'equity')
    await setVal(field('名稱'), 'Vanguard Total World')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0]).toEqual([
      'POST',
      '/v1/instruments',
      { symbol: 'VT', market: 'US', currency: 'USD', asset_class: 'equity', name: 'Vanguard Total World' },
    ])
    await w.find('[data-testid="archive-instrument"]').trigger('click')
    await flushPromises()
    expect(writes()[1]).toEqual(['PATCH', '/v1/instruments/i1', { status: 'archived' }])
  })
})

describe('RecurringSettings', () => {
  const tpl = {
    id: 't1', name: '房租', event_kind: 'general', payload: { finance: { expenses: [{ amount: '20000' }] } },
    every_months: 1, day_of_month: 5, next_on: '2026-12-05', status: 'active',
  }
  const ev = { id: 'e1', kind: 'general', status: 'confirmed', occurred_on: '2026-11-05', note: '訂閱', source: { type: 'chat', ref: '' } }
  function setup() {
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path === '/v1/recurring') return { items: [tpl] }
      if (m === 'GET' && path.startsWith('/v1/events?')) return { items: [ev], next: '' }
      if (m === 'GET' && path === '/v1/events/e1') return { ...ev, payload: { finance: { expenses: [{ amount: '390' }] } } }
      return {}
    })
    w = mount(RecurringSettings, { attachTo: document.body })
  }
  it('列表顯示狀態文字；暫停送完整範本的 PUT', async () => {
    setup()
    await flushPromises()
    expect(w.text()).toContain('房租')
    expect(w.text()).toContain('啟用中')
    await w.find('[data-testid="toggle-status"]').trigger('click')
    await flushPromises()
    expect(writes()[0]).toEqual(['PUT', '/v1/recurring/t1', {
      name: '房租', event_kind: 'general', payload: tpl.payload, every_months: 1, day_of_month: 5, next_on: '2026-12-05', status: 'paused',
    }])
  })
  it('調整下次日期', async () => {
    setup()
    await flushPromises()
    await w.find('[data-testid="edit-next"]').trigger('click')
    await setVal(field('下次日期'), '2027-01-05')
    btn('儲存').click()
    await flushPromises()
    expect(writes()[0][2]).toMatchObject({ next_on: '2027-01-05', status: 'active', name: '房租' })
  })
  it('從已入帳事件複製後帶入 payload 並新增', async () => {
    setup()
    await flushPromises()
    await w.find('[data-testid="add-template"]').trigger('click')
    await flushPromises()
    await setVal(field('從已入帳事件複製'), 'e1')
    await flushPromises()
    expect((field('名稱') as HTMLInputElement).value).toBe('訂閱')
    await setVal(field('下次日期'), '2026-12-05')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['POST', '/v1/recurring', {
      name: '訂閱', event_kind: 'general', payload: { finance: { expenses: [{ amount: '390' }] } },
      every_months: 1, day_of_month: 5, next_on: '2026-12-05',
    }])
  })
  it('沒選來源事件不送出', async () => {
    setup()
    await flushPromises()
    await w.find('[data-testid="add-template"]').trigger('click')
    await flushPromises()
    await setVal(field('名稱'), 'x')
    btn('建立').click()
    await flushPromises()
    expect(fieldError('從已入帳事件複製')).toContain('請先選擇')
    expect(writes()).toHaveLength(0)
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
