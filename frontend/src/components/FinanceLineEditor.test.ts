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
    expect(opts).toHaveLength(3)
    expect(opts[0].text()).toContain('支出')
    expect(opts[1].text()).toContain('轉移')
    expect(opts[2].text()).toContain('餘額')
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
    expect(input.element.closest('.field')!.textContent).toContain('金額不得為 0')
  })

  it('日期錯誤顯示在日期欄，其他錯誤顯示在表單上方', async () => {
    const w = await mountEditor({ error: new ApiError(400, 'invalid', '日期不正確', 'occurred_on') })
    expect(w.find('input[type="date"]').attributes('aria-invalid')).toBe('true')
    expect(w.text()).toContain('日期不正確')
    await w.setProps({ error: new ApiError(400, 'invalid', '草稿已變更') })
    expect(w.find('[role="alert"]').text()).toBe('草稿已變更')
  })

  describe('deduction 模式', () => {
    const cashRoute = () => {
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation(async (m: string, path: string) =>
        path.startsWith('/v1/accounts')
          ? { items: [{ id: 'c1', name: '現金', currency: 'TWD', status: 'active', type: 'cash' }] }
          : base(m, path),
      )
    }
    const one = (): Finance => ({
      expenses: [{ amount: '180', currency: 'TWD', merchant: '', item: '', note: '', category_id: 'cat1', tag_ids: [] }],
      balances: [{ account_id: 'c1', amount: '0', delta: '-180' }],
    })
    const submitted = (w: Awaited<ReturnType<typeof mountEditor>>) =>
      (w.emitted('submit')![0][0] as { finance: Finance }).finance

    it('支出可設定扣款帳戶，送出時重建扣款快照', async () => {
      cashRoute()
      const w = await mountEditor({ finance: one(), deduction: true })
      expect((w.find('select[name="deduct_account"]').element as HTMLSelectElement).value).toBe('c1')
      await w.find('input[name="amount"]').setValue('250')
      await w.find('form').trigger('submit')
      expect(submitted(w).balances).toEqual([{ account_id: 'c1', delta: '-250' }])
    })

    it('清除扣款帳戶時移除扣款快照', async () => {
      cashRoute()
      const w = await mountEditor({ finance: one(), deduction: true })
      await w.find('select[name="deduct_account"]').setValue('')
      await w.find('form').trigger('submit')
      expect(submitted(w).balances).toEqual([])
    })

    it('多筆支出時不顯示扣款帳戶', async () => {
      cashRoute()
      const f = one()
      f.expenses!.push({ ...f.expenses![0] })
      const w = await mountEditor({ finance: f, deduction: true })
      expect(w.find('select[name="deduct_account"]').exists()).toBe(false)
    })

    it('兩筆以上扣款快照時不顯示扣款帳戶，編輯支出不改動餘額列', async () => {
      cashRoute()
      const f = one()
      f.balances!.push({ account_id: 'c1', amount: '0', delta: '-30' })
      const w = await mountEditor({ finance: f, deduction: true })
      expect(w.find('select[name="deduct_account"]').exists()).toBe(false)
      await w.find('input[name="amount"]').setValue('250')
      await w.find('form').trigger('submit')
      expect(submitted(w).balances).toEqual(f.balances)
      expect(submitted(w).expenses![0].amount).toBe('250')
    })

    it('範本扣款快照的選單標籤顯示帶號差額', async () => {
      cashRoute()
      const f = one()
      f.expenses!.push({ ...f.expenses![0] })
      const w = await mountEditor({ finance: f, deduction: true })
      const labels = w.findAll('select[aria-label="要修改的明細"] option').map((o) => o.text())
      expect(labels[2]).toContain('−180')
      expect(labels[2]).not.toMatch(/ 0$/)
    })

    it('沒有 deduction 時不顯示扣款帳戶', async () => {
      cashRoute()
      const w = await mountEditor({ finance: one() })
      expect(w.find('select[name="deduct_account"]').exists()).toBe(false)
    })

    it('balances[0].account_id 錯誤顯示在扣款帳戶欄', async () => {
      cashRoute()
      const w = await mountEditor({ finance: one(), deduction: true })
      await w.setProps({ error: new ApiError(400, 'invalid', '帳戶已停用', 'balances[0].account_id') })
      expect(w.find('select[name="deduct_account"]').attributes('aria-invalid')).toBe('true')
      expect(w.text()).toContain('帳戶已停用')
    })
  })

  describe('餘額', () => {
    it('只有餘額時顯示 BalanceForm', async () => {
      const w = await mountEditor({ finance: { balances: [{ account_id: 'a1', amount: '10000' }] } })
      expect(w.find('select[aria-label="要修改的明細"]').exists()).toBe(false)
      expect(w.find('select[name="account_id"]').exists()).toBe(true)
      expect(w.find('input[name="amount"]').exists()).toBe(true)
    })

    it('支出加餘額時選擇清單有兩項，標籤為「餘額 <帳戶名> <金額>」', async () => {
      const w = await mountEditor({
        finance: { expenses: finance().expenses, balances: [{ account_id: 'a1', amount: '10000' }] },
      })
      const opts = w.find('select[aria-label="要修改的明細"]').findAll('option')
      expect(opts).toHaveLength(2)
      expect(opts[1].text()).toBe('餘額 玉山 10,000')
    })

    it('balances[0].amount 錯誤顯示在金額欄位下', async () => {
      const w = await mountEditor({ finance: { balances: [{ account_id: 'a1', amount: '10000' }] } })
      await w.setProps({ error: new ApiError(400, 'invalid', '金額不正確', 'balances[0].amount') })
      const input = w.find('input[name="amount"]')
      expect(input.attributes('aria-invalid')).toBe('true')
      expect(input.element.closest('.field')!.textContent).toContain('金額不正確')
    })

    it('送出後 finance.balances[0] 被取代、其他明細不變', async () => {
      const w = await mountEditor({
        finance: { expenses: finance().expenses, balances: [{ account_id: 'a1', amount: '10000' }] },
      })
      await w.find('select[aria-label="要修改的明細"]').setValue('1')
      await w.find('input[name="amount"]').setValue('12000')
      await w.find('form').trigger('submit')
      const out = w.emitted('submit')![0][0] as { finance: Finance }
      expect(out.finance.balances).toHaveLength(1)
      expect(out.finance.balances![0].amount).toBe('12000')
      expect(out.finance.balances![0].account_id).toBe('a1')
      expect(out.finance.expenses).toEqual(finance().expenses)
    })
  })
})
