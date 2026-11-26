import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import PricesSettings from './PricesSettings.vue'
import { ApiError } from '../../lib/api'
import { btn, field, fieldError, hasBtn, setVal } from './testHelpers'

let w: VueWrapper
const writes = () => apiMock.mock.calls.filter((c) => c[0] !== 'GET')
const gets = () => apiMock.mock.calls.filter((c) => c[0] === 'GET' && c[1] === '/v1/quotes')

const tsmc = { kind: 'price', market: 'TW', symbol: '2330', name: '台積電', value: '950', date: '2026-11-18', source: 'twse' }
const fx = { kind: 'fx', market: null, symbol: 'USDTWD', name: '', value: '31.5', date: '2026-11-18', source: 'yahoo' }

function setup(prices: unknown[], fxRow: unknown = fx, put?: () => unknown) {
  apiMock.mockImplementation(async (m: string, path: string) => {
    if (m === 'GET' && path === '/v1/quotes') return { prices, fx: [fxRow] }
    if (m === 'PUT' && put) return put()
    return {}
  })
}
async function mountPage() {
  w = mount(PricesSettings, { attachTo: document.body })
  await flushPromises()
}

beforeEach(() => apiMock.mockReset())
afterEach(() => {
  w.unmount()
  document.body.innerHTML = ''
})

describe('PricesSettings', () => {
  it('預設顯示投資標的分頁：代號、名稱、值、日期、來源標籤', async () => {
    setup([tsmc])
    await mountPage()
    const t = w.find('[data-testid="quote-row"]').text()
    for (const s of ['2330', '台積電', '950', '2026-11-18', '證交所']) expect(t).toContain(s)
  })

  it('來源標籤', async () => {
    setup([
      { ...tsmc, symbol: 'A', source: 'tpex' },
      { ...tsmc, symbol: 'B', source: 'yahoo' },
      { ...tsmc, symbol: 'C', source: 'manual' },
    ])
    await mountPage()
    const rows = w.findAll('[data-testid="quote-row"]').map((r) => r.text())
    expect(rows[0]).toContain('櫃買')
    expect(rows[1]).toContain('Yahoo')
    expect(rows[2]).toContain('手動')
  })

  it('無價格顯示「尚無價格」', async () => {
    setup([{ ...tsmc, value: null, date: '', source: '' }])
    await mountPage()
    expect(w.find('[data-testid="quote-row"]').text()).toContain('尚無價格')
  })

  it('沒有持有標的時顯示空狀態', async () => {
    setup([])
    await mountPage()
    expect(w.text()).toContain('目前沒有持有的標的')
  })

  it('匯率分頁無資料時顯示「尚無匯率」', async () => {
    apiMock.mockImplementation(async () => ({ prices: [], fx: [] }))
    await mountPage()
    await w.findAll('.st-tab').find((t) => t.text() === '匯率')!.trigger('click')
    expect(w.text()).toContain('尚無匯率')
    expect(w.text()).not.toContain('目前沒有持有的標的')
  })

  it('切到匯率分頁顯示美元匯率（USD/TWD）', async () => {
    setup([tsmc])
    await mountPage()
    const tabs = w.findAll('.st-tab')
    expect(tabs[0].attributes('aria-pressed')).toBe('true')
    await tabs.find((t) => t.text() === '匯率')!.trigger('click')
    expect(w.findAll('.st-tab').find((t) => t.text() === '匯率')!.attributes('aria-pressed')).toBe('true')
    expect(w.text()).toContain('美元匯率（USD/TWD）')
    expect(w.text()).toContain('31.5')
    expect(w.text()).not.toContain('台積電')
  })

  it('點列開啟編輯、預填目前值，送出 PUT 後重新載入', async () => {
    setup([tsmc])
    await mountPage()
    expect(gets()).toHaveLength(1)
    await w.find('[data-testid="quote-row"]').trigger('click')
    expect(document.body.textContent).toContain('修改 2330')
    expect(field('價格').value).toBe('950')
    await setVal(field('價格'), '960.5')
    btn('儲存').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['PUT', '/v1/quotes', { kind: 'price', market: 'TW', symbol: '2330', value: '960.5' }])
    expect(gets()).toHaveLength(2)
    expect(document.body.querySelector('form')).toBeNull()
  })

  it('匯率送出不帶 market', async () => {
    setup([tsmc])
    await mountPage()
    await w.findAll('.st-tab').find((t) => t.text() === '匯率')!.trigger('click')
    await w.find('[data-testid="quote-row"]').trigger('click')
    await setVal(field('匯率'), '32')
    btn('儲存').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['PUT', '/v1/quotes', { kind: 'fx', symbol: 'USDTWD', value: '32' }])
  })

  it('後端回 invalid/value 時錯誤顯示在價格欄位，Sheet 保持開啟', async () => {
    setup([tsmc], fx, () => {
      throw new ApiError(400, 'invalid', '價格格式不正確', 'value')
    })
    await mountPage()
    await w.find('[data-testid="quote-row"]').trigger('click')
    await setVal(field('價格'), 'abc')
    btn('儲存').click()
    await flushPromises()
    expect(fieldError('價格')).toContain('價格格式不正確')
    expect(document.body.querySelector('form')).not.toBeNull()
  })

  it('不再出現「新增手動價格」與刪除按鈕', async () => {
    setup([tsmc])
    await mountPage()
    expect(w.text()).not.toContain('新增手動價格')
    expect(hasBtn('刪除')).toBe(false)
    expect(w.find('[data-testid="add-price"]').exists()).toBe(false)
  })
})
