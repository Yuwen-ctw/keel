import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import PricesSettings from './PricesSettings.vue'
import { ApiError } from '../../lib/api'
import { btn, field, setVal } from './testHelpers'

let w: VueWrapper
const writes = () => apiMock.mock.calls.filter((c) => c[0] !== 'GET')

const instruments = [{ id: 'i1', symbol: '2330', market: 'TW', currency: 'TWD', asset_class: 'equity', name: '台積電', status: 'active' }]
const existing = { id: 'p1', kind: 'price', market: 'TW', symbol: '2330', date: '2026-11-17', value: '950', note: '盤後', created_at: '' }

function setup(list: unknown[], post?: () => unknown) {
  let items = list
  apiMock.mockImplementation(async (m: string, path: string, body?: Record<string, string>) => {
    if (m === 'GET' && path === '/v1/manual-prices') return { items }
    if (m === 'GET' && path === '/v1/instruments') return { items: instruments }
    if (m === 'POST') {
      if (post) return post()
      items = [{ ...existing, id: 'p2', ...body }, ...items]
      return {}
    }
    if (m === 'DELETE') {
      items = []
      return undefined
    }
    return {}
  })
}

beforeEach(() => apiMock.mockReset())
afterEach(() => {
  w.unmount()
  document.body.innerHTML = ''
})

describe('PricesSettings', () => {
  it('列出標的、日期、價格、備註', async () => {
    setup([existing])
    w = mount(PricesSettings, { attachTo: document.body })
    await flushPromises()
    const t = w.find('[data-testid="price-row"]').text()
    expect(t).toContain('2330')
    expect(t).toContain('台積電')
    expect(t).toContain('2026-11-17')
    expect(t).toContain('950')
    expect(t).toContain('盤後')
  })

  it('新增標的價格後列表出現該筆，價格以字串送出', async () => {
    setup([])
    w = mount(PricesSettings, { attachTo: document.body })
    await flushPromises()
    expect(w.text()).toContain('還沒有手動價格')
    await w.find('[data-testid="add-price"]').trigger('click')
    await setVal(field('標的'), 'i1')
    await setVal(field('日期'), '2026-11-18')
    await setVal(field('價格'), '960.5')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['POST', '/v1/manual-prices', { kind: 'price', market: 'TW', symbol: '2330', date: '2026-11-18', value: '960.5' }])
    expect(w.findAll('[data-testid="price-row"]')).toHaveLength(1)
    expect(w.text()).toContain('960.5')
  })

  it('新增美元匯率：symbol 固定 USDTWD，不送 market', async () => {
    setup([])
    w = mount(PricesSettings, { attachTo: document.body })
    await flushPromises()
    await w.find('[data-testid="add-price"]').trigger('click')
    await setVal(field('類型'), 'fx')
    await setVal(field('日期'), '2026-11-18')
    await setVal(field('價格'), '32')
    await setVal(field('備註'), '銀行牌告')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['POST', '/v1/manual-prices', { kind: 'fx', symbol: 'USDTWD', date: '2026-11-18', value: '32', note: '銀行牌告' }])
  })

  it('後端回 conflict 時錯誤顯示在表單上，表單保持開啟', async () => {
    setup([existing], () => {
      throw new ApiError(409, 'conflict', '同一標的在同一天已有手動價格')
    })
    w = mount(PricesSettings, { attachTo: document.body })
    await flushPromises()
    await w.find('[data-testid="add-price"]').trigger('click')
    await setVal(field('標的'), 'i1')
    await setVal(field('價格'), '951')
    btn('建立').click()
    await flushPromises()
    expect(document.body.querySelector('form [role="alert"]')?.textContent).toContain('同一標的在同一天已有手動價格')
    expect(document.body.querySelector('form')).not.toBeNull()
  })

  it('刪除前要先確認；取消不送請求，確認才送 DELETE', async () => {
    setup([existing])
    w = mount(PricesSettings, { attachTo: document.body })
    await flushPromises()
    await w.find('[data-testid="delete-price"]').trigger('click')
    await flushPromises()
    expect(writes()).toHaveLength(0)
    btn('取消').click()
    await flushPromises()
    expect(writes()).toHaveLength(0)
    await w.find('[data-testid="delete-price"]').trigger('click')
    await flushPromises()
    ;(document.body.querySelector('[data-testid="confirm-delete"]') as HTMLButtonElement).click()
    await flushPromises()
    expect(writes()).toEqual([['DELETE', '/v1/manual-prices/p1']])
    expect(w.findAll('[data-testid="price-row"]')).toHaveLength(0)
  })
})
