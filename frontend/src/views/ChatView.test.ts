import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import type { ChatEvent } from '../lib/sse'

const apiMock = vi.fn()
vi.mock('../lib/api', () => ({
  api: (...a: unknown[]) => apiMock(...a),
  apiBlob: vi.fn().mockResolvedValue(new Blob(['x'])),
  upload: vi.fn(),
  ApiError: class extends Error {},
}))
const sendMock = vi.fn()
vi.mock('../lib/sse', () => ({ sendMessage: (...a: unknown[]) => sendMock(...a) }))

import ChatView from './ChatView.vue'
import { refreshDraftSummary } from '../lib/draftSummary'

const m = (id: string, role: string, content: string, event_ids: string[] = []) => ({
  id,
  conversation_id: 'c1',
  seq: 1,
  role,
  content,
  attachment_ids: [],
  event_ids,
  created_at: '2026-11-19T10:00:00Z',
})

async function mountView() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/chat', component: ChatView },
      { path: '/chat/:id', component: ChatView },
      { path: '/review', component: { template: '<div/>' } },
    ],
  })
  router.push('/chat/c1')
  await router.isReady()
  const w = mount(ChatView, { global: { plugins: [router] }, attachTo: document.body })
  await flushPromises()
  return w
}

describe('ChatView', () => {
  beforeEach(() => {
    apiMock.mockReset()
    sendMock.mockReset()
    apiMock.mockImplementation(async (_method: string, path: string) => {
      if (path.startsWith('/v1/conversations/c1/messages')) return { items: [], next: '' }
      if (path === '/v1/conversations/c1') return { id: 'c1', title: '新對話', archived: false }
      if (path.startsWith('/v1/events/summary')) return { count: 0, expense_total: '0' }
      if (path.startsWith('/v1/events/'))
        return { id: path.split('/').pop(), status: 'draft', occurred_on: '2026-11-19', note: '午餐', kind: 'general' }
      return {}
    })
  })

  async function send(w: Awaited<ReturnType<typeof mountView>>, text: string) {
    await w.find('textarea').setValue(text)
    await w.find('form').trigger('submit')
    await flushPromises()
  }

  it('依序顯示使用者訊息、逐字文字與最終訊息', async () => {
    let emit!: (e: ChatEvent) => void
    let finish!: () => void
    sendMock.mockImplementation((_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
      emit = on
      return new Promise<void>((r) => (finish = r))
    })
    const w = await mountView()
    await send(w, '午餐 120')
    expect(w.find('textarea').attributes('disabled')).toBeDefined()
    emit({ type: 'user', message: m('m1', 'user', '午餐 120') })
    await flushPromises()
    expect(w.text()).toContain('午餐 120')
    emit({ type: 'delta', text: '好的' })
    emit({ type: 'delta', text: '，已記錄' })
    await flushPromises()
    expect(w.text()).toContain('好的，已記錄')
    emit({ type: 'done', message: m('m2', 'assistant', '已記錄 **午餐**', ['e1']), event_ids: ['e1'] })
    finish()
    await flushPromises()
    expect(w.find('strong').text()).toBe('午餐')
    expect(w.find('[data-testid="draft-slot"]').exists()).toBe(true)
    expect(w.find('textarea').attributes('disabled')).toBeUndefined()
  })

  it('error 事件：保留使用者訊息、顯示錯誤與草稿卡片、輸入框可再送出', async () => {
    sendMock.mockImplementation(async (_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
      on({ type: 'user', message: m('m1', 'user', '午餐 120') })
      on({ type: 'delta', text: '半' })
      on({ type: 'error', error: { code: 'internal', message: '暫時無法回應' }, event_ids: ['e9'] })
    })
    const w = await mountView()
    await send(w, '午餐 120')
    expect(w.text()).toContain('午餐 120')
    expect(w.find('[role="alert"]').text()).toContain('暫時無法回應')
    expect(w.findAll('[data-testid="draft-slot"]')).toHaveLength(1)
    const ta = w.find('textarea')
    expect(ta.attributes('disabled')).toBeUndefined()
    await ta.setValue('再試一次')
    expect((ta.element as HTMLTextAreaElement).value).toBe('再試一次')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(sendMock).toHaveBeenCalledTimes(2)
  })

  it('有草稿時顯示尚未入帳提示列', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/events/summary')) return { count: 3, expense_total: '450' }
      if (path.startsWith('/v1/conversations/c1/messages')) return { items: [], next: '' }
      return { id: 'c1', title: 't' }
    })
    await refreshDraftSummary()
    const w = await mountView()
    expect(w.text()).toContain('另有 3 筆、共 NT$450 尚未入帳')
  })
})
