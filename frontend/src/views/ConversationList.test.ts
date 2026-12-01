import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const apiMock = vi.fn()
vi.mock('../lib/api', () => ({
  api: (...a: unknown[]) => apiMock(...a),
  ApiError: class ApiError extends Error {
    status: number
    code: string
    constructor(status: number, code: string, message: string) {
      super(message)
      this.status = status
      this.code = code
    }
  },
}))

const replying = new Set<string>()
vi.mock('../lib/chatReplies', () => ({ replyState: (id: string) => ({ sending: replying.has(id) }) }))

import ConversationList from './ConversationList.vue'
import { ApiError } from '../lib/api'
import { notice } from '../lib/notice'

const items = [
  { id: 'c1', title: '第一個', model: 'a', created_at: '2026-11-20T00:00:00Z', last_active_at: '2026-11-20T00:00:00Z' },
  { id: 'c2', title: '第二個', model: 'a', created_at: '2026-11-21T00:00:00Z', last_active_at: '2026-11-21T00:00:00Z' },
]

async function mountList() {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: { template: '<div/>' } }] })
  const w = mount(ConversationList, { props: { modelValue: true }, global: { plugins: [router] }, attachTo: document.body })
  await flushPromises()
  return w
}
const clickText = async (text: string) => {
  const b = Array.from(document.body.querySelectorAll('button')).find((x) => x.textContent?.trim() === text)
  expect(b, `找不到按鈕 ${text}`).toBeTruthy()
  b!.click()
  await flushPromises()
}

describe('ConversationList 刪除', () => {
  beforeEach(() => {
    document.body.innerHTML = ''
    notice.value = null
    apiMock.mockReset()
    apiMock.mockImplementation(async (method: string) => {
      if (method === 'GET') return { items }
      return undefined
    })
  })

  it('載入對話列表時不帶 include_archived', async () => {
    await mountList()
    expect(apiMock).toHaveBeenCalledWith('GET', '/v1/conversations')
  })

  it('列上「刪除」→ 確認 → DELETE，成功後列移除並 emit deleted', async () => {
    const w = await mountList()
    await clickText('刪除')
    expect(document.body.textContent).toContain('刪除後無法復原')
    expect(apiMock).not.toHaveBeenCalledWith('DELETE', '/v1/conversations/c1')
    await clickText('確認刪除')
    expect(apiMock).toHaveBeenCalledWith('DELETE', '/v1/conversations/c1')
    expect(w.emitted('deleted')).toEqual([['c1']])
    expect(document.body.textContent).not.toContain('第一個')
    expect(document.body.textContent).toContain('第二個')
  })

  it('取消確認不刪除', async () => {
    const w = await mountList()
    await clickText('刪除')
    await clickText('取消')
    expect(apiMock).not.toHaveBeenCalledWith('DELETE', '/v1/conversations/c1')
    expect(w.emitted('deleted')).toBeUndefined()
  })

  it('409 顯示後端訊息，列保留', async () => {
    const msg = '這個對話還有 1 筆草稿，請先確認或捨棄'
    apiMock.mockImplementation(async (method: string) => {
      if (method === 'DELETE') throw new ApiError(409, 'conflict', msg)
      return { items }
    })
    const w = await mountList()
    await clickText('刪除')
    await clickText('確認刪除')
    expect(notice.value).toBe(msg)
    expect(document.body.textContent).toContain('第一個')
    expect(w.emitted('deleted')).toBeUndefined()
  })

  it('回覆中的對話（不限目前對話）刪除按鈕停用，其他對話仍可刪除', async () => {
    replying.clear()
    replying.add('c1')
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: { template: '<div/>' } }] })
    mount(ConversationList, { props: { modelValue: true, currentId: 'c2' }, global: { plugins: [router] }, attachTo: document.body })
    await flushPromises()
    const del = (name: string) => document.body.querySelector<HTMLButtonElement>(`button[aria-label="刪除 ${name}"]`)!
    expect(del('第一個').disabled).toBe(true)
    expect(del('第二個').disabled).toBe(false)
    del('第一個').click()
    await flushPromises()
    expect(document.body.textContent).not.toContain('刪除後無法復原')
  })
})
