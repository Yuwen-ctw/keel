import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import FinanceLinesBody from './FinanceLinesBody.vue'
import { resetCatalog } from '../lib/catalog'

beforeEach(() => {
  resetCatalog()
  apiMock.mockReset()
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/v1/accounts'))
      return { items: [{ id: 'a1', name: '中信活存', currency: 'TWD', status: 'active', type: 'cash' }] }
    return { items: [] }
  })
})

async function render(balance: Record<string, unknown>, deltaOnly = false) {
  const w = mount(FinanceLinesBody, { props: { finance: { balances: [{ account_id: 'a1', ...balance }] } as never, deltaOnly } })
  await flushPromises()
  return w
}

describe('FinanceLinesBody 餘額列', () => {
  it('範本的扣款快照只顯示帶號差額，無箭頭、不用警示色', async () => {
    const w = await render({ amount: '0', delta: '-2500' }, true)
    expect(w.find('.line').text()).toBe('扣款 中信活存 −2,500')
    expect(w.find('.line').text()).not.toContain('→')
    expect(w.find('.line').classes()).not.toContain('neg')
  })

  it('範本中的一般快照顯示為餘額與金額', async () => {
    const w = await render({ amount: '1000' }, true)
    expect(w.find('.line').text()).toBe('餘額 中信活存 1,000')
  })


  it('草稿的扣款快照顯示原本 → 改為與差額', async () => {
    const w = await render({ before: '52300', amount: '49800', delta: '-2500' })
    expect(w.find('.line').text()).toBe('扣款 中信活存 52,300 → 49,800（−2,500）')
  })

  it('已確認的一般快照用 prev_amount', async () => {
    const w = await render({ prev_amount: '52300', amount: '49800' })
    expect(w.find('.line').text()).toBe('餘額 中信活存 52,300 → 49,800（−2,500）')
  })

  it('扣款快照被修改金額後，差額為 amount − prev_amount', async () => {
    const w = await render({ prev_amount: '52300', amount: '50000', delta: '-2500' })
    expect(w.find('.line').text()).toBe('扣款 中信活存 52,300 → 50,000（−2,300）')
  })

  it('增加時差額帶正號', async () => {
    const w = await render({ before: '100', amount: '150' , delta: '50' })
    expect(w.find('.line').text()).toBe('扣款 中信活存 100 → 150（+50）')
  })

  it('沒有任何快照時顯示「無」並以警示色標示負數', async () => {
    const w = await render({ before: null, amount: '-2500', delta: '-2500' })
    const line = w.find('.line')
    expect(line.text()).toContain('無 → −2,500')
    expect(line.classes()).toContain('neg')
  })

  it('舊資料只顯示金額', async () => {
    const w = await render({ amount: '49800' })
    expect(w.find('.line').text()).toBe('餘額 中信活存 49,800')
    expect(w.find('.line').classes()).not.toContain('neg')
  })
})

describe('FinanceLinesBody 分類目錄載入中', () => {
  it('目錄尚未載入時不顯示「未分類」或標籤 id，載入後顯示名稱', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    apiMock.mockImplementation(async (_m: string, path: string) => {
      await gate
      if (path.startsWith('/v1/categories?kind=expense'))
        return { items: [{ id: 'cat1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null }] }
      if (path.startsWith('/v1/categories?kind=tag'))
        return { items: [{ id: 'tag1', kind: 'tag', name: '外食', parent_id: null, status: 'active', merged_into: null }] }
      return { items: [] }
    })
    const finance = { expenses: [{ amount: '180', merchant: '麥當勞', item: '', note: '', category_id: 'cat1', tag_ids: ['tag1'], budget_override_id: null }] }
    const w = mount(FinanceLinesBody, { props: { finance: finance as never } })
    await flushPromises()
    expect(w.text()).not.toContain('未分類')
    expect(w.text()).not.toContain('tag1')
    expect(w.findAll('.chip').filter((c) => c.text() === '')).toHaveLength(0)
    release()
    await flushPromises()
    expect(w.text()).toContain('餐飲')
    expect(w.text()).toContain('外食')
  })
})
