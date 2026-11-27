import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

const requestReapply = vi.fn((_ids: string[]) => Promise.resolve())
vi.mock('../lib/reapplyQueue', async (orig) => ({
  ...(await orig<typeof import('../lib/reapplyQueue')>()),
  requestReapply: (ids: string[]) => requestReapply(ids),
}))

import ReviewView from './ReviewView.vue'
import { ApiError } from '../lib/api'
import { resetCatalog } from '../lib/catalog'

const ev = (id: string) => ({
  id,
  kind: 'general',
  status: 'draft',
  occurred_on: '2026-11-19',
  note: '',
  source: { type: 'chat', ref: 'c' },
  payload: {
    finance: {
      expenses: [{ amount: '100', merchant: 'M' + id, item: '', note: '', category_id: 'cat1', tag_ids: [], budget_override_id: null }],
    },
  },
})

describe('ReviewView', () => {
  beforeEach(() => {
    apiMock.mockReset()
    requestReapply.mockClear()
    resetCatalog()
  })

  it('修改儲存後卡片仍留在列表；conflict 且仍是草稿的批次項目保留並顯示原因', async () => {
    apiMock.mockImplementation(async (method: string, path: string) => {
      if (path.startsWith('/v1/events?status=draft')) return { items: [ev('a'), ev('b')], next: '' }
      if (path.startsWith('/v1/categories')) return { items: [{ id: 'cat1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null }] }
      if (path.startsWith('/v1/accounts')) return { items: [] }
      if (path.startsWith('/v1/events/summary')) return { count: 2, expense_totals: [{ currency: 'TWD', amount: '200' }] }
      if (method === 'POST' && path === '/v1/events/b/confirm') throw new ApiError(409, 'conflict', '修改目標已被作廢，請重新提出修改')
      const m = /^\/v1\/events\/(\w+)$/.exec(path)
      if (m) return ev(m[1])
      throw new Error('unexpected ' + path)
    })
    const w = mount(ReviewView, { attachTo: document.body })
    await flushPromises()
    await w.findAll('button').find((b) => b.text() === '修改')!.trigger('click')
    await flushPromises()
    ;(document.body.querySelector('form') as HTMLFormElement).dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    expect(w.findAll('[data-testid="draft-slot"]')).toHaveLength(2)
    await w.findAll('input[data-select]')[1].setValue(true)
    await w.findAll('button').find((b) => b.text().includes('批次確認'))!.trigger('click')
    await flushPromises()
    expect(w.text()).toContain('修改目標已被作廢')
    expect(w.findAll('[data-testid="draft-slot"]')).toHaveLength(2)
  })

  it('勾選三筆批次確認；失敗的留在列表並顯示原因（非 ApiError 顯示中文）', async () => {
    const confirms: string[] = []
    apiMock.mockImplementation(async (method: string, path: string) => {
      if (path.startsWith('/v1/events?status=draft')) return { items: [ev('a'), ev('b'), ev('c')], next: '' }
      if (path.startsWith('/v1/categories')) return { items: [] }
      if (path.startsWith('/v1/accounts')) return { items: [] }
      if (path.startsWith('/v1/events/summary')) return { count: 1, expense_totals: [{ currency: 'TWD', amount: '100' }] }
      if (method === 'POST' && path.endsWith('/confirm')) {
        confirms.push(path)
        if (path.includes('/b/')) throw new ApiError(400, 'invalid', '預算已超出')
        if (path.includes('/c/')) throw new TypeError('Failed to fetch')
        return undefined
      }
      const m = /^\/v1\/events\/(\w+)$/.exec(path)
      if (m) return ev(m[1])
      throw new Error('unexpected ' + path)
    })
    const w = mount(ReviewView)
    await flushPromises()
    expect(w.findAll('[data-testid="draft-slot"]')).toHaveLength(3)
    const boxes = w.findAll('input[type="checkbox"][data-select]')
    await boxes[0].setValue(true)
    await boxes[1].setValue(true)
    await boxes[2].setValue(true)
    await w.findAll('button').find((b) => b.text().includes('批次確認'))!.trigger('click')
    await flushPromises()
    expect(confirms).toEqual(['/v1/events/a/confirm', '/v1/events/b/confirm', '/v1/events/c/confirm'])
    expect(w.text()).toContain('預算已超出')
    // 非 ApiError 的英文訊息不外露，改顯示中文
    expect(w.text()).toContain('連線失敗，請稍後再試')
    expect(w.text()).not.toContain('Failed to fetch')
    expect(w.findAll('[data-testid="draft-slot"]')).toHaveLength(2)
  })

  it('批次確認成功後重新載入分類快取', async () => {
    let catCalls = 0
    apiMock.mockImplementation(async (method: string, path: string) => {
      if (path.startsWith('/v1/events?status=draft')) return { items: [ev('a')], next: '' }
      if (path.startsWith('/v1/categories')) {
        catCalls++
        return { items: [] }
      }
      if (path.startsWith('/v1/accounts')) return { items: [] }
      if (path.startsWith('/v1/events/summary')) return { count: 0, expense_totals: [] }
      if (method === 'POST' && path.endsWith('/confirm')) return undefined
      const m = /^\/v1\/events\/(\w+)$/.exec(path)
      if (m) return ev(m[1])
      throw new Error('unexpected ' + path)
    })
    const w = mount(ReviewView)
    await flushPromises()
    const before = catCalls
    await w.find('input[data-select]').setValue(true)
    await w.findAll('button').find((b) => b.text().includes('批次確認'))!.trigger('click')
    await flushPromises()
    expect(catCalls).toBeGreaterThan(before)
  })
})

describe('ReviewView 套用到過去紀錄的詢問', () => {
  const settingsEv = (id: string, foods: string[]) => ({
    id, kind: 'settings_change', status: 'draft', occurred_on: '2026-11-27', note: '', source: { type: 'chat', ref: 'c' },
    payload: { settings: { ops: foods.map((f) => ({ op: 'food_update', id: f, food: { name: f } })) } },
  })
  const events: Record<string, ReturnType<typeof settingsEv>> = {
    s1: settingsEv('s1', ['f1']),
    s2: settingsEv('s2', ['f1']),
    s3: settingsEv('s3', ['f2']),
  }
  beforeEach(() => {
    apiMock.mockReset()
    requestReapply.mockClear()
    resetCatalog()
    apiMock.mockImplementation(async (method: string, path: string) => {
      if (path.startsWith('/v1/events?status=draft')) return { items: [{ id: 's1' }, { id: 's2' }, { id: 's3' }], next: '' }
      if (path.startsWith('/v1/categories')) return { items: [] }
      if (path.startsWith('/v1/accounts')) return { items: [] }
      if (path.startsWith('/v1/diet/foods')) return { foods: [] }
      if (path.startsWith('/v1/events/summary')) return { count: 0, expense_totals: [] }
      if (method === 'POST' && path === '/v1/events/s3/confirm') throw new ApiError(422, 'invalid', '食品已刪除')
      const c = /^\/v1\/events\/(\w+)\/confirm$/.exec(path)
      if (c) return { ...events[c[1]], status: 'confirmed' }
      const m = /^\/v1\/events\/(\w+)$/.exec(path)
      if (m) return events[m[1]]
      return {}
    })
  })

  it('批次確認：成功的設定變更草稿的食品一次排入佇列，重複只排一次，失敗的不排', async () => {
    const w = mount(ReviewView, { attachTo: document.body })
    await flushPromises()
    await w.findAll('button').find((b) => b.text() === '全選')?.trigger('click')
    for (const box of w.findAll('input[data-select]')) await box.setValue(true)
    await w.findAll('button').find((b) => b.text().includes('批次確認'))!.trigger('click')
    await flushPromises()
    expect(requestReapply).toHaveBeenCalledTimes(1)
    expect(requestReapply).toHaveBeenCalledWith(['f1'])
    w.unmount()
  })

  it('單筆確認後卡片從列表移除：仍排入詢問', async () => {
    const w = mount(ReviewView, { attachTo: document.body })
    await flushPromises()
    await w.findAll('button').find((b) => b.text() === '確認套用')!.trigger('click')
    await flushPromises()
    expect(requestReapply).toHaveBeenCalledWith(['f1'])
    expect(w.findAll('[data-testid="draft-slot"]')).toHaveLength(2)
    w.unmount()
  })
})

describe('ReviewView 批次確認的請求數', () => {
  it('以確認的回應取得內容，不另外讀取事件', async () => {
    apiMock.mockReset()
    requestReapply.mockClear()
    resetCatalog()
    const settings = { ops: [{ op: 'food_update', id: 'f1', food: { name: 'f1' } }] }
    const doc = (status: string) => ({ id: 's1', kind: 'settings_change', status, occurred_on: '2026-11-27', note: '', source: { type: 'chat', ref: 'c' }, payload: { settings } })
    apiMock.mockImplementation(async (method: string, path: string) => {
      if (path.startsWith('/v1/events?status=draft')) return { items: [{ id: 's1' }], next: '' }
      if (path.startsWith('/v1/categories') || path.startsWith('/v1/accounts')) return { items: [] }
      if (path.startsWith('/v1/diet/foods')) return { foods: [] }
      if (path.startsWith('/v1/events/summary')) return { count: 0, expense_totals: [] }
      if (method === 'POST' && path === '/v1/events/s1/confirm') return doc('confirmed')
      if (path === '/v1/events/s1') return doc('draft')
      return {}
    })
    const w = mount(ReviewView, { attachTo: document.body })
    await flushPromises()
    const gets = () => apiMock.mock.calls.filter((c) => c[0] === 'GET' && c[1] === '/v1/events/s1').length
    const before = gets()
    await w.find('input[data-select]').setValue(true)
    await w.findAll('button').find((b) => b.text().includes('批次確認'))!.trigger('click')
    await flushPromises()
    expect(gets()).toBe(before)
    expect(requestReapply).toHaveBeenCalledWith(['f1'])
    w.unmount()
  })
})
