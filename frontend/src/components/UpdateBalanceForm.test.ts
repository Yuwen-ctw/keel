import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
vi.mock('../lib/dates', async (orig) => ({
  ...(await orig<typeof import('../lib/dates')>()),
  todayTaipei: () => '2026-12-05',
}))

import UpdateBalanceForm from './UpdateBalanceForm.vue'
import { ApiError } from '../lib/api'

type Props = { accountId: string; type: string; currency: 'TWD' | 'USD'; balance: string | null }
const base: Props = { accountId: 'a1', type: 'cash', currency: 'TWD', balance: '52300' }

function mountForm(over: Partial<Props> = {}) {
  return mount(UpdateBalanceForm, { props: { ...base, ...over } })
}
const btn = (w: ReturnType<typeof mountForm>, text: string) => w.findAll('button').find((b) => b.text() === text)!
async function type(w: ReturnType<typeof mountForm>, value: string) {
  await w.get('input[type="text"]').setValue(value)
}
const preview = (w: ReturnType<typeof mountForm>) => w.find('[data-testid="ub-preview"]')
async function submit(w: ReturnType<typeof mountForm>) {
  await w.get('form').trigger('submit')
  await flushPromises()
}
const lastBody = () => apiMock.mock.calls.at(-1)![2] as Record<string, unknown>

beforeEach(() => {
  apiMock.mockReset()
  apiMock.mockResolvedValue({ created: true, event: {} })
})

describe('UpdateBalanceForm', () => {
  it('現金帳戶預設「增減」「減少」，送出 delta 為負數', async () => {
    const w = mountForm()
    expect(btn(w, '增減').attributes('aria-pressed')).toBe('true')
    expect(btn(w, '減少').attributes('aria-pressed')).toBe('true')
    await type(w, '3200')
    expect(preview(w).text()).toBe('52,300 → 49,100（−3,200）')
    await submit(w)
    expect(apiMock).toHaveBeenCalledWith('POST', '/v1/events/manual', expect.objectContaining({ id: expect.any(String) }))
    expect(lastBody()).toMatchObject({
      kind: 'general',
      occurred_on: '2026-12-05',
      note: '',
      payload: { finance: { balances: [{ account_id: 'a1', delta: '-3200' }] } },
    })
    expect(w.emitted('saved')).toHaveLength(1)
  })

  it('選「增加」送出正數 delta', async () => {
    const w = mountForm()
    await btn(w, '增加').trigger('click')
    await type(w, '800')
    expect(preview(w).text()).toBe('52,300 → 53,100（+800）')
    await submit(w)
    expect(lastBody()).toMatchObject({ payload: { finance: { balances: [{ account_id: 'a1', delta: '800' }] } } })
  })

  it('非現金帳戶只有設定餘額，預填目前餘額', async () => {
    const w = mountForm({ type: 'credit_card', balance: '1200' })
    expect(w.findAll('button').some((b) => b.text() === '增減')).toBe(false)
    expect((w.get('input[type="text"]').element as HTMLInputElement).value).toBe('1200')
    await type(w, '1500')
    await submit(w)
    expect(lastBody()).toMatchObject({ payload: { finance: { balances: [{ account_id: 'a1', amount: '1500' }] } } })
  })

  it('設定餘額的預覽差額以字串計算', async () => {
    const w = mountForm()
    await btn(w, '設定餘額').trigger('click')
    await type(w, '50000')
    expect(preview(w).text()).toBe('52,300 → 50,000（−2,300）')
  })

  it('切換模式清空另一個模式的金額', async () => {
    const w = mountForm()
    await type(w, '3200')
    await btn(w, '設定餘額').trigger('click')
    expect((w.get('input[type="text"]').element as HTMLInputElement).value).toBe('')
    await type(w, '100')
    await btn(w, '增減').trigger('click')
    expect((w.get('input[type="text"]').element as HTMLInputElement).value).toBe('')
  })

  it('增減金額為空或 0：欄位錯誤，不送出', async () => {
    const w = mountForm()
    await submit(w)
    expect(w.text()).toContain('請輸入增減金額')
    await type(w, '0')
    await submit(w)
    expect(w.text()).toContain('增減金額須大於 0')
    expect(apiMock).not.toHaveBeenCalled()
  })

  it('沒有快照：預覽「無 → −100」並以警示色顯示', async () => {
    const w = mountForm({ balance: null })
    await type(w, '100')
    expect(preview(w).text()).toBe('無 → −100（−100）')
    expect(preview(w).classes()).toContain('neg')
  })

  it('不合法的輸入不顯示預覽', async () => {
    const w = mountForm()
    await type(w, '12abc')
    expect(preview(w).exists()).toBe(false)
    await type(w, '1.23456')
    expect(preview(w).exists()).toBe(false)
  })

  it('頁首餘額變動後預覽跟著更新', async () => {
    const w = mountForm()
    await type(w, '3200')
    await w.setProps({ balance: '60000' })
    expect(preview(w).text()).toBe('60,000 → 56,800（−3,200）')
  })

  it('美元帳戶：預覽 US$ 格式，送出的 delta 不含千分位', async () => {
    const w = mountForm({ currency: 'USD', balance: '5000' })
    await type(w, '1,200')
    expect(preview(w).text()).toBe('US$5,000 → US$3,800（−US$1,200）')
    await submit(w)
    expect(lastBody()).toMatchObject({ payload: { finance: { balances: [{ account_id: 'a1', delta: '-1200' }] } } })
  })

  it('送出中欄位與按鈕停用', async () => {
    let release!: (v: unknown) => void
    apiMock.mockImplementation(() => new Promise((r) => (release = r)))
    const w = mountForm()
    await type(w, '100')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.findAll('input').every((i) => i.attributes('disabled') !== undefined)).toBe(true)
    expect(w.findAll('button').every((b) => b.attributes('disabled') !== undefined)).toBe(true)
    release({ created: true, event: {} })
    await flushPromises()
  })

  it('後端錯誤 balances[0].delta 顯示在金額欄位；其他錯誤在表單上方', async () => {
    apiMock.mockRejectedValueOnce(new ApiError(400, 'invalid', '增減後餘額不可為負', 'balances[0].delta'))
    const w = mountForm()
    await type(w, '100')
    await submit(w)
    const field = w.findAll('label.field')[0]
    expect(field.text()).toContain('增減後餘額不可為負')
    expect(w.emitted('saved')).toBeUndefined()

    apiMock.mockRejectedValueOnce(new ApiError(400, 'invalid', '備註太長', 'note'))
    await submit(w)
    expect(w.findAll('label.field')[0].text()).not.toContain('增減後餘額不可為負')
    expect(w.get('form > p.err').text()).toBe('備註太長')
  })

  it('設定餘額與原本相同仍可送出', async () => {
    const w = mountForm({ type: 'liability', balance: '1200' })
    await submit(w)
    expect(lastBody()).toMatchObject({ payload: { finance: { balances: [{ account_id: 'a1', amount: '1200' }] } } })
    expect(w.emitted('saved')).toHaveLength(1)
  })

  it('取消事件', async () => {
    const w = mountForm()
    await btn(w, '取消').trigger('click')
    expect(w.emitted('cancel')).toHaveLength(1)
  })
})
