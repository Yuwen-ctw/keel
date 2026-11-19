import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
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
    resetCatalog()
  })

  it('勾選兩筆批次確認；失敗的留在列表並顯示原因', async () => {
    const confirms: string[] = []
    apiMock.mockImplementation(async (method: string, path: string) => {
      if (path.startsWith('/v1/events?status=draft')) return { items: [ev('a'), ev('b'), ev('c')], next: '' }
      if (path.startsWith('/v1/categories')) return { items: [] }
      if (path.startsWith('/v1/accounts')) return { items: [] }
      if (path.startsWith('/v1/events/summary')) return { count: 1, expense_total: '100' }
      if (method === 'POST' && path.endsWith('/confirm')) {
        confirms.push(path)
        if (path.includes('/b/')) throw new ApiError(400, 'invalid', '預算已超出')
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
    await w.findAll('button').find((b) => b.text().includes('批次確認'))!.trigger('click')
    await flushPromises()
    expect(confirms).toEqual(['/v1/events/a/confirm', '/v1/events/b/confirm'])
    expect(w.text()).toContain('預算已超出')
    expect(w.findAll('[data-testid="draft-slot"]')).toHaveLength(2)
  })
})
