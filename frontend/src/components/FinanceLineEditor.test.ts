import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import FinanceLineEditor from './FinanceLineEditor.vue'
import { ApiError } from '../lib/api'
import { resetCatalog } from '../lib/catalog'
import type { Finance } from '../lib/financeLines'

function route() {
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/v1/categories?kind=expense'))
      return { items: [{ id: 'cat1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null }] }
    if (path.startsWith('/v1/categories')) return { items: [] }
    if (path.startsWith('/v1/accounts'))
      return {
        items: [
          { id: 'a1', name: '玉山', currency: 'TWD', status: 'active', type: 'bank' },
          { id: 'a2', name: '國泰', currency: 'TWD', status: 'active', type: 'bank' },
        ],
      }
    throw new Error('unexpected ' + path)
  })
}

const finance = (): Finance => ({
  expenses: [{ amount: '180', merchant: '麥當勞', item: '午餐', note: '', category_id: 'cat1', tag_ids: [] }],
  transfers: [{ from_account_id: 'a1', to_account_id: 'a2', amount_from: '5000', amount_to: '5000', fx_rate: null, note: '' }],
  balances: [{ account_id: 'a1', amount: '10000' }],
})

async function mountEditor(props: Record<string, unknown> = {}) {
  const w = mount(FinanceLineEditor, {
    props: { finance: finance(), occurredOn: '2026-11-19', saving: false, error: null, ...props },
  })
  await flushPromises()
  return w
}

describe('FinanceLineEditor', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    route()
  })

  it('一筆支出與一筆轉移：選轉移改金額，只替換該筆並保留其他明細', async () => {
    const w = await mountEditor()
    const pick = w.find('select[aria-label="要修改的明細"]')
    const opts = pick.findAll('option')
    expect(opts).toHaveLength(2)
    expect(opts[0].text()).toContain('支出')
    expect(opts[1].text()).toContain('轉移')
    await pick.setValue('1')
    await w.find('input[name="amount_from"]').setValue('6000')
    await w.find('form').trigger('submit')
    const out = w.emitted('submit')![0][0] as { finance: Finance; occurred_on: string | null }
    expect(out.occurred_on).toBe('2026-11-19')
    expect(out.finance.expenses).toEqual(finance().expenses)
    expect(out.finance.transfers![0].amount_from).toBe('6000')
    expect(out.finance.balances).toEqual(finance().balances)
  })

  it('occurredOn 為 null 時沒有日期欄位，送出的 occurred_on 為 null', async () => {
    const w = await mountEditor({ occurredOn: null })
    expect(w.find('input[type="date"]').exists()).toBe(false)
    await w.find('form').trigger('submit')
    const out = w.emitted('submit')![0][0] as { occurred_on: string | null }
    expect(out.occurred_on).toBeNull()
  })

  it('錯誤欄位為 transfers[0].amount_from 且目前選轉移時，錯誤顯示在轉出金額欄', async () => {
    const w = await mountEditor()
    await w.find('select[aria-label="要修改的明細"]').setValue('1')
    await w.setProps({ error: new ApiError(400, 'invalid', '金額不得為 0', 'transfers[0].amount_from') })
    const input = w.find('input[name="amount_from"]')
    expect(input.attributes('aria-invalid')).toBe('true')
    expect(input.element.parentElement!.textContent).toContain('金額不得為 0')
  })

  it('日期錯誤顯示在日期欄，其他錯誤顯示在表單上方', async () => {
    const w = await mountEditor({ error: new ApiError(400, 'invalid', '日期不正確', 'occurred_on') })
    expect(w.find('input[type="date"]').attributes('aria-invalid')).toBe('true')
    expect(w.text()).toContain('日期不正確')
    await w.setProps({ error: new ApiError(400, 'invalid', '草稿已變更') })
    expect(w.find('[role="alert"]').text()).toBe('草稿已變更')
  })
})
