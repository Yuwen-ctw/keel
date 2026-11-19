import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import AccountsSettings from './AccountsSettings.vue'
import { ApiError } from '../../lib/api'
import { resetCatalog } from '../../lib/catalog'
import { btn, field, fieldError, hasBtn, setVal } from './testHelpers'

const accounts = [
  { id: 'a1', name: '玉山活存', institution: '玉山', type: 'cash', currency: 'TWD', status: 'active' },
  { id: 'a2', name: '舊信用卡', institution: '', type: 'credit_card', currency: 'TWD', status: 'closed' },
]

let w: VueWrapper
function setup() {
  apiMock.mockImplementation(async (m: string, path: string) => {
    if (m === 'GET' && path === '/v1/accounts') return { items: accounts }
    if (m === 'GET' && path.startsWith('/v1/categories')) return { items: [] }
    return {}
  })
  w = mount(AccountsSettings, { attachTo: document.body })
}
const writes = () => apiMock.mock.calls.filter((c) => c[0] !== 'GET')

describe('AccountsSettings', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
  })
  afterEach(() => {
    w.unmount()
    document.body.innerHTML = ''
  })

  it('列表顯示名稱、類型、幣別與狀態文字', async () => {
    setup()
    await flushPromises()
    const rows = w.findAll('[data-testid="account-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('玉山活存')
    expect(rows[0].text()).toContain('現金')
    expect(rows[0].text()).toContain('TWD')
    expect(rows[0].text()).toContain('使用中')
    expect(rows[1].text()).toContain('已關閉')
  })

  it('新增證券帳戶未選籃子邊界 → 前端提示且不送出', async () => {
    setup()
    await flushPromises()
    await w.find('[data-testid="add-account"]').trigger('click')
    await setVal(field('名稱'), '富邦證券')
    await setVal(field('類型'), 'brokerage')
    btn('建立').click()
    await flushPromises()
    expect(fieldError('籃子邊界')).toContain('請選擇籃子邊界')
    expect(writes()).toHaveLength(0)
  })

  it('選了籃子邊界後送出正確內容', async () => {
    setup()
    await flushPromises()
    await w.find('[data-testid="add-account"]').trigger('click')
    await setVal(field('名稱'), '富邦證券')
    await setVal(field('類型'), 'brokerage')
    await setVal(field('籃子邊界'), 'account')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0]).toEqual([
      'POST',
      '/v1/accounts',
      { name: '富邦證券', institution: '', type: 'brokerage', currency: 'TWD', basket_mode: 'account' },
    ])
  })

  it('非證券帳戶建立不帶 basket_mode', async () => {
    setup()
    await flushPromises()
    await w.find('[data-testid="add-account"]').trigger('click')
    await setVal(field('名稱'), '錢包')
    btn('建立').click()
    await flushPromises()
    expect(writes()[0][2]).toEqual({ name: '錢包', institution: '', type: 'cash', currency: 'TWD' })
  })

  it('後端欄位錯誤顯示在欄位下方', async () => {
    setup()
    apiMock.mockImplementation(async (m: string, path: string) => {
      if (m === 'GET' && path === '/v1/accounts') return { items: accounts }
      if (m === 'GET') return { items: [] }
      throw new ApiError(422, 'invalid', '名稱不得為空', 'name')
    })
    await flushPromises()
    await w.find('[data-testid="add-account"]').trigger('click')
    btn('建立').click()
    await flushPromises()
    expect(fieldError('名稱')).toBe('名稱不得為空')
  })

  it('改名與關閉帳戶走 PATCH', async () => {
    setup()
    await flushPromises()
    await w.findAll('[data-testid="account-row"]')[0].find('[data-testid="edit-account"]').trigger('click')
    await setVal(field('名稱'), '玉山薪轉')
    btn('儲存').click()
    await flushPromises()
    expect(writes()[0]).toEqual(['PATCH', '/v1/accounts/a1', { name: '玉山薪轉' }])
    await w.findAll('[data-testid="account-row"]')[0].find('[data-testid="edit-account"]').trigger('click')
    expect(hasBtn('關閉帳戶')).toBe(true)
    btn('關閉帳戶').click()
    await flushPromises()
    expect(writes()[1]).toEqual(['PATCH', '/v1/accounts/a1', { status: 'closed' }])
  })
})
