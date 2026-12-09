import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import type { ChatEvent } from '../lib/sse'

const apiMock = vi.fn()
vi.mock('../lib/api', () => ({
  api: (...a: unknown[]) => apiMock(...a),
  apiBlob: vi.fn().mockResolvedValue(new Blob(['x'])),
  upload: vi.fn(),
  ApiError: class ApiError extends Error {
    status: number
    code: string
    field?: string
    constructor(status: number, code: string, message: string, field?: string) {
      super(message)
      this.status = status
      this.code = code
      this.field = field
    }
  },
}))
vi.mock('../lib/auth', async () => {
  const { ref } = await import('vue')
  return { currentUser: ref({ uid: 'u1', email: 'me@example.com' }) }
})
const sendMock = vi.fn()
vi.mock('../lib/sse', () => ({ sendMessage: (...a: unknown[]) => sendMock(...a) }))

import ChatView from './ChatView.vue'
import PhotoViewer from '../components/PhotoViewer.vue'
import { refreshDraftSummary } from '../lib/draftSummary'
import { ApiError, apiBlob, upload } from '../lib/api'
import { notice } from '../lib/notice'
import { isTyping, setBusySource } from '../lib/appUpdate'
import { currentUser } from '../lib/auth'
import { anyReplying, resetReplies } from '../lib/chatReplies'
import { addDraftAttachment, loadDraft, saveText, uploadingAny } from '../lib/composerDrafts'

// 前一個測試的元件留著會在 debounce 後寫入草稿，污染下一個測試
enableAutoUnmount(afterEach)

let testRouter: ReturnType<typeof createRouter>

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

async function mountView(path = '/chat/c1') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/chat', component: ChatView },
      { path: '/chat/:id', component: ChatView },
      { path: '/review', component: { template: '<div/>' } },
    ],
  })
  testRouter = router
  router.push(path)
  await router.isReady()
  const w = mount(ChatView, { global: { plugins: [router] }, attachTo: document.body })
  await flushPromises()
  return w
}

type View = Awaited<ReturnType<typeof mountView>>
// 對話輸入框（contenteditable）：以整段文字取代內容後發出 input 事件，相當於原本 textarea 的 setValue
const box = (w: View) => w.find('[role="textbox"]')
const boxText = (w: View) => box(w).element.textContent
async function typeInto(w: View, text: string) {
  box(w).element.textContent = text
  await box(w).trigger('input')
}

describe('ChatView', () => {
  beforeEach(() => {
    resetReplies()
    localStorage.clear()
    apiMock.mockReset()
    sendMock.mockReset()
    apiMock.mockImplementation(async (_method: string, path: string) => {
      if (path.startsWith('/v1/conversations/c1/messages')) return { items: [], next: '' }
      if (path === '/v1/conversations/c2') return { id: 'c2', title: '第二個' }
      if (path.startsWith('/v1/conversations/c2/messages')) return { items: [], next: '' }
      if (path === '/v1/conversations/c1') return { id: 'c1', title: '新對話' }
      if (path.startsWith('/v1/events/summary')) return { count: 0, expense_totals: [] }
      if (path.startsWith('/v1/events/'))
        return { id: path.split('/').pop(), status: 'draft', occurred_on: '2026-11-19', note: '午餐', kind: 'general' }
      return {}
    })
  })

  async function send(w: Awaited<ReturnType<typeof mountView>>, text: string) {
    await typeInto(w, text)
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
    expect(box(w).attributes('aria-disabled')).toBe('true')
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
    expect(box(w).attributes('aria-disabled')).toBeUndefined()
  })

  it('error 事件：保留使用者訊息、顯示錯誤與草稿卡片、輸入框可再送出', async () => {
    sendMock.mockImplementation(async (_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
      on({ type: 'user', message: m('m1', 'user', '午餐 120') })
      on({ type: 'delta', text: '半' })
      on({ type: 'error', error: { code: 'internal', message: '暫時無法回應' }, event_ids: ['e9'], shown_event_ids: ['e9'] })
    })
    const w = await mountView()
    await send(w, '午餐 120')
    expect(w.text()).toContain('午餐 120')
    expect(w.find('[role="alert"]').text()).toContain('暫時無法回應')
    expect(w.findAll('[data-testid="draft-slot"]')).toHaveLength(1)
    expect(box(w).attributes('aria-disabled')).toBeUndefined()
    await typeInto(w, '再試一次')
    expect(boxText(w)).toBe('再試一次')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(sendMock).toHaveBeenCalledTimes(2)
  })

  it('有草稿時對話頁不顯示尚未確認提示列', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/events/summary')) return { count: 3, expense_totals: [{ currency: 'TWD', amount: '450' }] }
      if (path.startsWith('/v1/conversations/c1/messages')) return { items: [], next: '' }
      return { id: 'c1', title: 't' }
    })
    await refreshDraftSummary()
    const w = await mountView()
    expect(w.find('.draft-notice').exists()).toBe(false)
    expect(w.text()).not.toContain('尚未確認')
  })

  it('AI 取代或捨棄草稿後，同一事件只顯示在最後一則訊息，且卡片重新讀取', async () => {
    let amount = '120'
    let status = 'draft'
    const event = (id: string) => ({
      id,
      kind: 'general',
      status,
      occurred_on: '2026-11-19',
      note: '',
      payload: {
        finance: {
          expenses: [{ amount, merchant: '午餐', item: '', note: '', category_id: 'x', tag_ids: [], budget_override_id: null }],
        },
      },
    })
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/conversations/c1/messages'))
        return { items: [m('m1', 'assistant', '已記錄午餐', ['e1'])], next: '' }
      if (path === '/v1/conversations/c1') return { id: 'c1', title: 't' }
      if (path.startsWith('/v1/events/summary')) return { count: 1, expense_totals: [{ currency: 'TWD', amount }] }
      if (path === '/v1/events/e1') return event('e1')
      return { items: [] }
    })
    let emit!: (e: ChatEvent) => void
    sendMock.mockImplementation((_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
      emit = on
      return new Promise<void>(() => {}) // 串流維持開著，事件由測試送出
    })
    const w = await mountView()
    expect(w.findAll('[data-testid="draft-slot"]')[0].text()).toContain('120')

    await send(w, '改成 150')
    amount = '150'
    emit({ type: 'user', message: m('m2', 'user', '改成 150') })
    emit({ type: 'done', message: m('m3', 'assistant', '已改成 150', ['e1']), event_ids: ['e1'] })
    await flushPromises()
    const cards = w.findAll('[data-testid="draft-slot"]')
    expect(cards).toHaveLength(1)
    expect(cards[0].text()).toContain('150')
    expect(cards[0].text()).not.toContain('120')

    await send(w, '不要了')
    status = 'discarded'
    emit({ type: 'error', error: { code: 'internal', message: '暫時無法回應' }, event_ids: ['e1'], shown_event_ids: [] })
    await flushPromises()
    for (const c of w.findAll('[data-testid="draft-slot"]')) expect(c.text()).toContain('已捨棄')
  })

  it('無效的對話連結：改接續最近的對話，不卡在空白畫面', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/conversations/bad')) throw new ApiError(404, 'not_found', '找不到對話')
      if (path === '/v1/conversations') return { items: [{ id: 'c1', title: '午餐' }] }
      if (path.startsWith('/v1/conversations/c1/messages')) return { items: [m('m1', 'user', '午餐 120')], next: '' }
      if (path === '/v1/conversations/c1') return { id: 'c1', title: '午餐' }
      return { count: 0, expense_totals: [] }
    })
    notice.value = null
    const w = await mountView('/chat/bad')
    await flushPromises()
    expect(testRouter.currentRoute.value.fullPath).toBe('/chat/c1')
    expect(w.find('h1').text()).toBe('午餐')
    expect(w.text()).toContain('午餐 120')
    expect(notice.value).toBeNull()
  })

  it('每日 AI 用量已達上限：顯示後端訊息並保留輸入內容', async () => {
    sendMock.mockRejectedValue(new ApiError(429, 'rate_limited', '今日 AI 用量已達上限，明天 00:00 重置'))
    const w = await mountView()
    await send(w, '午餐 120')
    expect(w.find('[role="alert"]').text()).toContain('今日 AI 用量已達上限，明天 00:00 重置')
    expect(box(w).element.textContent).toBe('午餐 120')
    expect(box(w).attributes('aria-disabled')).toBeUndefined()
  })

  it('對話 ID 以 encodeURIComponent 放進 API 網址', async () => {
    await mountView('/chat/a%3Fb')
    const paths = apiMock.mock.calls.map((c) => c[1] as string)
    expect(paths).toContain('/v1/conversations/a%3Fb')
    expect(paths.some((p) => p.startsWith('/v1/conversations/a%3Fb/messages?limit='))).toBe(true)
    expect(paths.some((p) => p.startsWith('/v1/conversations/a?b'))).toBe(false)
  })

  it('done 後約 2 秒重新讀取標題', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      sendMock.mockImplementation(async (_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
        on({ type: 'user', message: m('m1', 'user', 'hi') })
        on({ type: 'done', message: m('m2', 'assistant', 'ok'), event_ids: [] })
      })
      const w = await mountView()
      await send(w, 'hi')
      apiMock.mockImplementation(async (_m: string, path: string) =>
        path === '/v1/conversations/c1' ? { id: 'c1', title: '午餐記錄' } : { count: 0, expense_totals: [] },
      )
      expect(w.find('h1').text()).toBe('新對話')
      await vi.advanceTimersByTimeAsync(2100)
      await flushPromises()
      expect(w.find('h1').text()).toBe('午餐記錄')
    } finally {
      vi.useRealTimers()
    }
  })

  it('移除圖片按鈕：視覺為圖示加 8px，點擊區以 ::before 擴到 var(--tap)（jsdom 不計算版面，改檢查樣式原始碼）', async () => {
    const src = (await import('./ChatView.vue?raw')).default
    expect(src).toContain('.remove::before')
    expect(src).toContain('inset: calc((var(--icon-sm) + 8px - var(--tap)) / 2)')
  })

  it('跨日插入日期分隔線，每則訊息顯示台北時間', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-11-25T04:00:00Z')) // 台北 11/25 12:00
    try {
      apiMock.mockImplementation(async (_method: string, path: string) => {
        if (path.startsWith('/v1/conversations/c1/messages'))
          return {
            items: [
              { ...m('m3', 'assistant', '好的'), created_at: '2026-11-25T01:01:00Z' },
              { ...m('m2', 'user', '晚餐 200'), created_at: '2026-11-25T01:00:00Z' },
              { ...m('m1', 'user', '午餐 120'), created_at: '2026-11-23T04:30:00Z' },
            ],
            next: '',
          }
        if (path === '/v1/conversations/c1') return { id: 'c1', title: '新對話' }
        if (path.startsWith('/v1/events/summary')) return { count: 0, expense_totals: [] }
        return {}
      })
      const w = await mountView()
      expect(w.findAll('.day-sep').map((x) => x.text())).toEqual(['11/23（一）', '今天'])
      expect(w.findAll('.msg-time').map((x) => x.text())).toEqual(['12:30', '09:00', '09:01'])
    } finally {
      vi.useRealTimers()
    }
  })

  describe('用量浮出框', () => {
    const usage = { calls: 3, tokens: 12340, model: 'gemini-3.8-flash' }
    function withMessages(items: unknown[]) {
      apiMock.mockImplementation(async (_method: string, path: string) => {
        if (path.startsWith('/v1/conversations/c1/messages')) return { items: [...items].reverse(), next: '' }
        if (path === '/v1/conversations/c1') return { id: 'c1', title: '新對話' }
        if (path.startsWith('/v1/events/summary')) return { count: 0, expense_totals: [] }
        return {}
      })
    }

    it('平常不顯示；點擊 AI 回覆後顯示模型、呼叫次數與 token，點其他地方關閉', async () => {
      withMessages([m('m1', 'user', '午餐 120'), { ...m('m2', 'assistant', '好的'), usage }])
      const w = await mountView()
      expect(w.find('.usage-pop').exists()).toBe(false)
      await w.find('.bubble.ai').trigger('click')
      const pop = w.find('.usage-pop')
      expect(pop.text()).toContain('3 次呼叫')
      expect(pop.text()).toContain('12,340 tokens')
      expect(pop.text()).toContain('gemini-3.8-flash')
      expect(pop.text()).not.toContain('US$')
      document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
      await flushPromises()
      expect(w.find('.usage-pop').exists()).toBe(false)
    })

    it('再點同一則回覆關閉；同時只開一個', async () => {
      withMessages([{ ...m('a1', 'assistant', '一'), usage }, { ...m('a2', 'assistant', '二'), usage: { ...usage, calls: 1 } }])
      const w = await mountView()
      const bubbles = w.findAll('.bubble.ai')
      await bubbles[0].trigger('click')
      await bubbles[1].trigger('click')
      expect(w.findAll('.usage-pop')).toHaveLength(1)
      expect(w.find('.usage-pop').text()).toContain('1 次呼叫')
      await bubbles[1].trigger('click')
      expect(w.find('.usage-pop').exists()).toBe(false)
    })

    it('用量浮出框不含金額；沒有用量的回覆點了沒有反應', async () => {
      withMessages([{ ...m('a1', 'assistant', '一'), usage: { ...usage, model: 'gemini-3.5-flash-lite' } }, m('a2', 'assistant', '二')])
      const w = await mountView()
      const bubbles = w.findAll('.bubble.ai')
      await bubbles[0].trigger('click')
      expect(w.find('.usage-pop').text()).toContain('gemini-3.5-flash-lite')
      expect(w.find('.usage-pop').text()).not.toContain('US$')
      await bubbles[1].trigger('click')
      expect(w.find('.usage-pop').exists()).toBe(false)
    })

    it('浮出框往上展開，最新一則回覆的浮出框不會被捲動區底部裁掉（jsdom 不計算版面，改檢查樣式原始碼）', async () => {
      const src = (await import('../components/UsagePopover.vue?raw')).default
      expect(src).toContain('bottom: calc(100% + 4px)')
      expect(src).not.toContain('top: calc(100% + 4px)')
    })

    it('串流完成的新回覆也能看到用量', async () => {
      sendMock.mockImplementation(async (_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
        on({ type: 'user', message: m('u1', 'user', '午餐 120') })
        on({ type: 'done', message: { ...m('a1', 'assistant', '好的'), usage }, event_ids: [] })
      })
      const w = await mountView()
      await send(w, '午餐 120')
      await w.find('.bubble.ai').trigger('click')
      expect(w.find('.usage-pop').text()).toContain('3 次呼叫')
    })
  })

  describe('模型選單與資訊卡', () => {
    let conv = { id: 'c1', title: 't', model: 'b', created_at: '2026-11-26T01:12:00Z' }
    let statsBody: unknown = { messages: 0, tokens: 0, by_model: [] }
    let statsCalls = 0
    beforeEach(() => {
      conv = { id: 'c1', title: 't', model: 'b', created_at: '2026-11-26T01:12:00Z' }
      statsBody = { messages: 18, tokens: 685, by_model: [{ model: 'b', calls: 1, tokens: 550 }, { model: 'a', calls: 2, tokens: 135 }] }
      statsCalls = 0
      apiMock.mockImplementation(async (_method: string, path: string) => {
        if (path === '/v1/models') return { items: ['a', 'b'], default: 'a' }
        if (path === '/v1/conversations' && _method === 'GET') return { items: [{ id: 'c2' }] }
        if (_method === 'DELETE') return undefined
        if (path === '/v1/conversations/c1/stats') {
          statsCalls++
          return statsBody
        }
        if (path.startsWith('/v1/conversations/c1/messages')) return { items: [], next: '' }
        if (path === '/v1/conversations/c1') return { ...conv }
        if (path.startsWith('/v1/events/summary')) return { count: 0, expense_totals: [] }
        return {}
      })
    })
    type W = Awaited<ReturnType<typeof mountView>>
    const plus = (w: W) => w.find('button[aria-label="更多功能"]')
    const menuItem = (w: W, name: string) => w.findAll('.composer-menu .item').find((i) => i.text().includes(name))!
    const openMenu = async (w: W) => {
      await plus(w).trigger('click')
    }
    const modelRow = (w: W) => menuItem(w, '模型')
    const pickModel = async (name: string) => {
      const row = Array.from(document.querySelectorAll<HTMLElement>('[role="radio"]')).find((r) => r.textContent?.includes(name))!
      row.click()
      await flushPromises()
    }

    it('原本的模型下拉不存在，選單的模型列顯示對話目前的模型', async () => {
      const w = await mountView()
      expect(w.find('select').exists()).toBe(false)
      await openMenu(w)
      expect(modelRow(w).text()).toContain('b')
      expect(w.text()).not.toContain('已停用')
    })

    it('＋ → 相機／圖片會觸發檔案選擇', async () => {
      const w = await mountView()
      const input = w.find('input[type="file"]')
      const click = vi.spyOn(input.element as HTMLInputElement, 'click')
      await openMenu(w)
      await menuItem(w, '相機／圖片').trigger('click')
      expect(click).toHaveBeenCalled()
    })

    it('檔案選擇不指定 capture，手機可選相機或相簿', async () => {
      const w = await mountView()
      expect(w.find('input[type="file"]').attributes('capture')).toBeUndefined()
    })

    it('＋ → 模型 → 彈窗選擇時送出 PATCH 更新對話', async () => {
      const w = await mountView()
      await openMenu(w)
      await modelRow(w).trigger('click')
      await flushPromises()
      expect(document.querySelector('[role="dialog"]')?.getAttribute('aria-label')).toBe('選擇模型')
      await pickModel('a')
      expect(apiMock).toHaveBeenCalledWith('PATCH', '/v1/conversations/c1', { model: 'a' })
      expect(document.querySelector('[role="dialog"]')).toBeNull()
      await openMenu(w)
      expect(modelRow(w).text()).toContain('a')
    })

    it('PATCH 失敗時顯示錯誤，選單小字仍為原模型', async () => {
      notice.value = null
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation(async (method: string, path: string, body?: unknown) => {
        if (method === 'PATCH') throw new ApiError(400, 'invalid', '不支援的模型', 'model')
        return base(method, path, body)
      })
      const w = await mountView()
      await openMenu(w)
      await modelRow(w).trigger('click')
      await flushPromises()
      await pickModel('a')
      expect(notice.value).toBe('不支援的模型')
      await openMenu(w)
      expect(modelRow(w).text()).toContain('b')
      expect(modelRow(w).text()).not.toContain('a')
    })

    it('回覆串流中模型列停用', async () => {
      let finish!: () => void
      sendMock.mockImplementation(() => new Promise<void>((r) => (finish = r)))
      const w = await mountView()
      await send(w, 'hi')
      await openMenu(w)
      expect(modelRow(w).attributes('disabled')).toBeDefined()
      finish()
      await flushPromises()
      expect(modelRow(w).attributes('disabled')).toBeUndefined()
    })

    it('對話模型已停用時顯示提示，回覆完成後提示消失', async () => {
      conv.model = 'gone'
      let emit!: (e: ChatEvent) => void
      sendMock.mockImplementation((_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
        emit = on
        return new Promise<void>(() => {}) // 串流維持開著，事件由測試送出
      })
      const w = await mountView()
      expect(w.text()).toContain('原模型 gone 已停用，接下來會使用 a')
      await openMenu(w)
      expect(modelRow(w).text()).toContain('a')
      await send(w, 'hi')
      conv.model = 'a' // 後端回覆後把對話模型寫回
      emit({ type: 'done', message: m('m2', 'assistant', 'ok'), event_ids: [] })
      await flushPromises()
      expect(w.text()).not.toContain('已停用')
    })

    it('頁面不再常駐顯示累計 token，進入時也不讀 stats', async () => {
      const w = await mountView()
      expect(w.text()).not.toContain('累計')
      expect(w.find('.conv-usage').exists()).toBe(false)
      expect(statsCalls).toBe(0)
    })

    describe('對話資訊卡', () => {
      const openCard = async (w: Awaited<ReturnType<typeof mountView>>) => {
        await w.find('button[aria-label="對話資訊"]').trigger('click')
        await flushPromises()
      }
      const body = () => document.body
      const clickText = async (text: string) => {
        const b = Array.from(body().querySelectorAll('button')).find((x) => x.textContent?.trim() === text)
        expect(b, `找不到按鈕 ${text}`).toBeTruthy()
        b!.click()
        await flushPromises()
      }

      it('點 ⓘ 讀取 stats 並顯示卡片，點外面關閉', async () => {
        const w = await mountView()
        expect(w.find('.info').exists()).toBe(false)
        await openCard(w)
        expect(statsCalls).toBe(1)
        expect(w.find('.info').text()).toContain('18 則')
        expect(w.find('.info').text()).toContain('685')
        expect(w.find('.by-model').exists()).toBe(true)
        document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
        await flushPromises()
        expect(w.find('.info').exists()).toBe(false)
      })

      it('重新打開卡片時先清掉舊數字，讀取完成前顯示「—」', async () => {
        let resolveStats!: (v: unknown) => void
        const base = apiMock.getMockImplementation()!
        const w = await mountView()
        await openCard(w)
        expect(w.find('.info').text()).toContain('685')
        await openCard(w) // 收合
        apiMock.mockImplementation(async (method: string, path: string, b?: unknown) => {
          if (path === '/v1/conversations/c1/stats') return new Promise((r) => (resolveStats = r))
          return base(method, path, b)
        })
        await openCard(w)
        expect(w.find('.info').text()).not.toContain('685')
        expect(w.find('.info').text()).toContain('—')
        resolveStats({ messages: 1, tokens: 7, by_model: [] })
        await flushPromises()
        expect(w.find('.info').text()).toContain('1 則')
      })

      it('按 Escape 關閉卡片，焦點回到 ⓘ', async () => {
        const w = await mountView()
        await openCard(w)
        document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
        await flushPromises()
        expect(w.find('.info').exists()).toBe(false)
        expect(document.activeElement?.getAttribute('aria-label')).toBe('對話資訊')
      })

      it('ⓘ 按鈕與其他圖示按鈕同為 var(--tap) 大小（jsdom 不計算版面，改檢查樣式原始碼）', async () => {
        const src = await import('./ChatView.vue?raw')
        const rule = src.default.match(/\.info-btn \{[^}]*\}/)?.[0] ?? ''
        expect(rule).not.toMatch(/width|height/)
        await mountView()
        expect(document.querySelector('button[aria-label="對話資訊"]')?.classList.contains('icon')).toBe(true)
      })

      it('再點 ⓘ 會收合卡片', async () => {
        const w = await mountView()
        await openCard(w)
        await openCard(w)
        expect(w.find('.info').exists()).toBe(false)
      })

      it('卡片開著時 done 後重新讀取 stats，標題更新後再讀一次', async () => {
        vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
        try {
          let emit!: (e: ChatEvent) => void
          sendMock.mockImplementation((_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
            emit = on
            return new Promise<void>(() => {}) // 串流維持開著，事件由測試送出
          })
          const w = await mountView()
          await openCard(w)
          await send(w, 'hi')
          const before = statsCalls
          statsBody = { messages: 20, tokens: 1200, by_model: [{ model: 'a', calls: 3, tokens: 1200 }] }
          emit({ type: 'done', message: m('m2', 'assistant', 'ok'), event_ids: [] })
          await flushPromises()
          expect(statsCalls).toBe(before + 1)
          expect(w.find('.info').text()).toContain('1,200')
          await vi.advanceTimersByTimeAsync(2100)
          await flushPromises()
          expect(statsCalls).toBe(before + 2)
        } finally {
          vi.useRealTimers()
        }
      })

      it('卡片關閉時 done 後不讀 stats', async () => {
        let emit!: (e: ChatEvent) => void
        sendMock.mockImplementation((_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
          emit = on
          return new Promise<void>(() => {}) // 串流維持開著，事件由測試送出
        })
        const w = await mountView()
        await send(w, 'hi')
        emit({ type: 'done', message: m('m2', 'assistant', 'ok'), event_ids: [] })
        await flushPromises()
        expect(statsCalls).toBe(0)
      })

      it('回覆中資訊卡的刪除按鈕停用', async () => {
        sendMock.mockImplementation(() => new Promise<void>(() => {}))
        const w = await mountView()
        await openCard(w)
        expect(w.find('button.delete').attributes('disabled')).toBeUndefined()
        await send(w, 'hi')
        expect(w.find('button.delete').attributes('disabled')).toBeDefined()
      })

      it('刪除：先出現確認（刪除後無法復原），確認後送 DELETE 並導向最近的對話', async () => {
        const w = await mountView()
        await openCard(w)
        await w.find('button.delete').trigger('click')
        await flushPromises()
        expect(body().textContent).toContain('刪除後無法復原')
        expect(apiMock).not.toHaveBeenCalledWith('DELETE', '/v1/conversations/c1')
        await clickText('確認刪除')
        expect(apiMock).toHaveBeenCalledWith('DELETE', '/v1/conversations/c1')
        expect(testRouter.currentRoute.value.path).toBe('/chat/c2')
        expect(body().textContent).not.toContain('刪除後無法復原')
      })

      it('取消確認不送 DELETE', async () => {
        const w = await mountView()
        await openCard(w)
        await w.find('button.delete').trigger('click')
        await flushPromises()
        await clickText('取消')
        expect(apiMock).not.toHaveBeenCalledWith('DELETE', '/v1/conversations/c1')
        expect(body().textContent).not.toContain('刪除後無法復原')
      })

      it('刪除後沒有其他對話時新建一個', async () => {
        const base = apiMock.getMockImplementation()!
        apiMock.mockImplementation(async (method: string, path: string, b?: unknown) => {
          if (method === 'GET' && path === '/v1/conversations') return { items: [] }
          if (method === 'POST' && path === '/v1/conversations') return { id: 'c9' }
          return base(method, path, b)
        })
        const w = await mountView()
        await openCard(w)
        await w.find('button.delete').trigger('click')
        await flushPromises()
        await clickText('確認刪除')
        expect(apiMock).toHaveBeenCalledWith('POST', '/v1/conversations')
        expect(testRouter.currentRoute.value.path).toBe('/chat/c9')
      })

      it('409 顯示後端訊息並留在原對話', async () => {
        const base = apiMock.getMockImplementation()!
        const msg = '這個對話還有 2 筆草稿，請先確認或捨棄'
        apiMock.mockImplementation(async (method: string, path: string, b?: unknown) => {
          if (method === 'DELETE') throw new ApiError(409, 'conflict', msg)
          return base(method, path, b)
        })
        const w = await mountView()
        await openCard(w)
        await w.find('button.delete').trigger('click')
        await flushPromises()
        await clickText('確認刪除')
        expect(notice.value).toBe(msg)
        expect(testRouter.currentRoute.value.path).toBe('/chat/c1')
        expect(body().textContent).not.toContain('刪除後無法復原')
      })

      it('確認框開著時切換對話：確認框關閉，不會刪到新開的對話', async () => {
        const base = apiMock.getMockImplementation()!
        apiMock.mockImplementation(async (method: string, path: string, b?: unknown) => {
          if (path === '/v1/conversations/c2') return { id: 'c2', title: '第二個', model: 'a' }
          if (path.startsWith('/v1/conversations/c2/messages')) return { items: [], next: '' }
          return base(method, path, b)
        })
        const w = await mountView()
        await openCard(w)
        await w.find('button.delete').trigger('click')
        await flushPromises()
        expect(body().textContent).toContain('刪除後無法復原')
        await testRouter.push('/chat/c2')
        await flushPromises()
        expect(body().textContent).not.toContain('刪除後無法復原')
        expect(Array.from(body().querySelectorAll('button')).some((x) => x.textContent?.trim() === '確認刪除')).toBe(false)
        expect(apiMock).not.toHaveBeenCalledWith('DELETE', '/v1/conversations/c2')
      })

      it('回覆串流中，對話列表裡目前對話的刪除按鈕停用', async () => {
        const base = apiMock.getMockImplementation()!
        apiMock.mockImplementation(async (method: string, path: string, b?: unknown) => {
          if (method === 'GET' && path === '/v1/conversations')
            return { items: [{ id: 'c1', title: 't' }, { id: 'c2', title: '第二個' }] }
          return base(method, path, b)
        })
        sendMock.mockImplementation(() => new Promise<void>(() => {}))
        const w = await mountView()
        await send(w, 'hi')
        await w.find('button[aria-label="對話列表"]').trigger('click')
        await flushPromises()
        const del = (name: string) => body().querySelector<HTMLButtonElement>(`button[aria-label="刪除 ${name}"]`)!
        expect(del('t').disabled).toBe(true)
        expect(del('第二個').disabled).toBe(false)
      })
    })
  })

  describe('輸入草稿與背景回覆', () => {
    // 可控的串流：每次送出留下 emit 與 finish
    type Stream = { emit: (e: ChatEvent) => void; finish: () => void; signal: AbortSignal; convId: string }
    let streams: Stream[]
    beforeEach(() => {
      streams = []
      sendMock.mockImplementation((convId: string, _b: unknown, on: (e: ChatEvent) => void, signal: AbortSignal) =>
        new Promise<void>((r) => streams.push({ emit: on, finish: r, signal, convId })),
      )
    })
    const pickFile = async (w: Awaited<ReturnType<typeof mountView>>) => {
      const input = w.find('input[type="file"]')
      Object.defineProperty(input.element, 'files', { value: [new File(['x'], 'a.png', { type: 'image/png' })], configurable: true })
      await input.trigger('change')
    }

    it('換對話再回來，各自的輸入框內容保留', async () => {
      const w = await mountView()
      await typeInto(w, 'c1 的草稿')
      await testRouter.push('/chat/c2')
      await flushPromises()
      expect(boxText(w)).toBe('')
      await typeInto(w, 'c2 的草稿')
      await testRouter.push('/chat/c1')
      await flushPromises()
      expect(boxText(w)).toBe('c1 的草稿')
      await testRouter.push('/chat/c2')
      await flushPromises()
      expect(boxText(w)).toBe('c2 的草稿')
      w.unmount()
    })

    it('重新掛載後還原文字與附件', async () => {
      saveText('u1', 'c1', '晚餐')
      addDraftAttachment('u1', 'c1', 'att1')
      const w = await mountView()
      expect(boxText(w)).toBe('晚餐')
      expect(w.findAll('.preview')).toHaveLength(1)
      expect(box(w).attributes('data-persisted')).toBeDefined()
      w.unmount()
    })

    it('草稿中的引用還原為引用節點，送出的 text 為標記字串', async () => {
      const id = '11111111-2222-3333-4444-555555555555'
      saveText('u1', 'c1', `早餐[無糖豆漿 · 統一](food:${id}) 一杯`)
      sendMock.mockImplementation(() => new Promise(() => {}))
      const w = await mountView()
      const span = box(w).find('span.mention')
      expect(span.text()).toBe('無糖豆漿 · 統一')
      expect(boxText(w)).not.toContain(id)
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(sendMock.mock.calls[0][1]).toMatchObject({ text: `早餐[無糖豆漿 · 統一](food:${id}) 一杯` })
      w.unmount()
    })

    it('輸入後卸載立即寫入，不等 debounce', async () => {
      const w = await mountView()
      await typeInto(w, '還沒存')
      w.unmount()
      expect(loadDraft('u1', 'c1')?.text).toBe('還沒存')
    })

    it('預覽縮圖回 404 時從草稿移除該附件', async () => {
      vi.mocked(apiBlob).mockRejectedValueOnce(new ApiError(404, 'not_found', '找不到'))
      addDraftAttachment('u1', 'c1', 'dead')
      const w = await mountView()
      await flushPromises()
      expect(w.findAll('.preview')).toHaveLength(0)
      expect(loadDraft('u1', 'c1')).toBeNull()
      w.unmount()
    })

    it('縮圖因網路錯誤讀不到時保留草稿裡的附件', async () => {
      vi.mocked(apiBlob).mockRejectedValueOnce(new TypeError('Failed to fetch'))
      addDraftAttachment('u1', 'c1', 'flaky')
      const w = await mountView()
      await flushPromises()
      expect(w.findAll('.preview')).toHaveLength(1)
      expect(loadDraft('u1', 'c1')?.attachments.map((a) => a.id)).toEqual(['flaky'])
    })

    it('送出後離開、在 user 事件前回到同一對話：user 事件清空新畫面的輸入', async () => {
      const w = await mountView()
      await send(w, '午餐 120')
      w.unmount()
      const w2 = await mountView()
      streams[0].emit({ type: 'user', message: m('m1', 'user', '午餐 120') })
      await flushPromises()
      expect(boxText(w2)).toBe('')
      expect(loadDraft('u1', 'c1')).toBeNull()
    })

    it('送出後離開再回到同一對話：回覆完成後由新畫面重讀標題', async () => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      try {
        let titled = false
        const base = apiMock.getMockImplementation()!
        apiMock.mockImplementation(async (method: string, path: string, b?: unknown) => {
          if (path === '/v1/conversations/c1') return { id: 'c1', title: titled ? '午餐紀錄' : '' }
          return base(method, path, b)
        })
        const w = await mountView()
        await send(w, '午餐 120')
        w.unmount()
        const w2 = await mountView()
        titled = true
        streams[0].emit({ type: 'done', message: m('m2', 'assistant', 'ok'), event_ids: [] })
        await flushPromises()
        await vi.advanceTimersByTimeAsync(2100)
        await flushPromises()
        expect(w2.find('h1.title').text()).toBe('午餐紀錄')
      } finally {
        vi.useRealTimers()
      }
    })

    it('上傳中離開再回到同一對話：顯示上傳中、不能送出，完成後附件出現在畫面', async () => {
      let finish!: (v: unknown) => void
      vi.mocked(upload).mockImplementation(() => new Promise((r) => (finish = r)))
      const w = await mountView()
      await pickFile(w)
      await flushPromises()
      w.unmount()
      const w2 = await mountView()
      await typeInto(w2, '有字')
      expect(w2.text()).toContain('上傳中')
      expect(w2.find('button.send').attributes('disabled')).toBeDefined()
      finish({ id: 'att1' })
      await flushPromises()
      expect(w2.findAll('.preview')).toHaveLength(1)
      expect(w2.find('button.send').attributes('disabled')).toBeUndefined()
    })

    it('登出時還在上傳：完成後不重建前一位使用者的草稿', async () => {
      let finish!: (v: unknown) => void
      vi.mocked(upload).mockImplementation(() => new Promise((r) => (finish = r)))
      const w = await mountView()
      await pickFile(w)
      await flushPromises()
      w.unmount()
      currentUser.value = null
      localStorage.clear()
      finish({ id: 'att1' })
      await flushPromises()
      currentUser.value = { uid: 'u1', email: 'me@example.com' }
      expect(localStorage.getItem('keel:composer:u1')).toBeNull()
    })

    it('輸入後 300ms 內刪除目前對話：不把文字寫回已刪除對話的草稿', async () => {
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation(async (method: string, path: string, b?: unknown) => {
        if (method === 'DELETE') return undefined
        if (method === 'GET' && path === '/v1/conversations') return { items: [{ id: 'c2' }] }
        if (path === '/v1/conversations/c1') return { id: 'c1', title: 't', created_at: '2026-11-19T00:00:00Z', last_active_at: '2026-11-19T00:00:00Z' }
        if (path === '/v1/conversations/c1/stats') return { messages: 0, tokens: 0, by_model: [] }
        return base(method, path, b)
      })
      const w = await mountView()
      await typeInto(w, '打到一半')
      await w.find('button[aria-label="對話資訊"]').trigger('click')
      await flushPromises()
      await w.find('button.delete').trigger('click')
      await flushPromises()
      const confirm = [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === '確認刪除')!
      confirm.click()
      await flushPromises()
      await testRouter.isReady()
      await flushPromises()
      expect(loadDraft('u1', 'c1')).toBeNull()
    })

    it('上傳中切換對話，附件進原對話草稿、不出現在新對話', async () => {
      let finish!: (v: unknown) => void
      vi.mocked(upload).mockImplementation(() => new Promise((r) => (finish = r)))
      const w = await mountView()
      await pickFile(w)
      await testRouter.push('/chat/c2')
      await flushPromises()
      finish({ id: 'att1' })
      await flushPromises()
      expect(w.findAll('.preview')).toHaveLength(0)
      expect(loadDraft('u1', 'c1')?.attachments.map((a) => a.id)).toEqual(['att1'])
      expect(loadDraft('u1', 'c2')).toBeNull()
      w.unmount()
    })

    it('上傳中卸載，完成後附件進原對話草稿且 uploadingAny 回 false', async () => {
      let finish!: (v: unknown) => void
      vi.mocked(upload).mockImplementation(() => new Promise((r) => (finish = r)))
      const w = await mountView()
      await pickFile(w)
      await flushPromises()
      expect(uploadingAny.value).toBe(true)
      w.unmount()
      finish({ id: 'att1' })
      await flushPromises()
      expect(uploadingAny.value).toBe(false)
      expect(loadDraft('u1', 'c1')?.attachments.map((a) => a.id)).toEqual(['att1'])
    })

    it('送出成功清除草稿；串流前失敗保留輸入', async () => {
      const w = await mountView()
      await typeInto(w, '午餐 120')
      await w.find('form').trigger('submit')
      await flushPromises()
      streams[0].emit({ type: 'user', message: m('m1', 'user', '午餐 120') })
      await flushPromises()
      expect(boxText(w)).toBe('')
      expect(loadDraft('u1', 'c1')).toBeNull()
      streams[0].emit({ type: 'done', message: m('m2', 'assistant', 'ok'), event_ids: [] })
      streams[0].finish()
      await flushPromises()

      sendMock.mockRejectedValueOnce(new ApiError(429, 'rate_limited', '今日用量已達上限'))
      await typeInto(w, '晚餐 200')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(boxText(w)).toBe('晚餐 200')
      expect(w.find('[role="alert"]').text()).toContain('今日用量已達上限')
      w.unmount()
      expect(loadDraft('u1', 'c1')?.text).toBe('晚餐 200')
    })

    it('對話不存在時清除該對話草稿', async () => {
      saveText('u1', 'c1', '孤兒草稿')
      apiMock.mockImplementation(async (_m: string, path: string) => {
        if (path.startsWith('/v1/conversations/c1')) throw new ApiError(404, 'not_found', '找不到')
        if (path === '/v1/conversations') return { items: [] }
        return {}
      })
      const w = await mountView()
      expect(loadDraft('u1', 'c1')).toBeNull()
      w.unmount()
    })

    it('回覆中卸載再掛載，顯示累積的串流文字並持續更新', async () => {
      const w = await mountView()
      await send(w, '午餐 120')
      streams[0].emit({ type: 'user', message: m('m1', 'user', '午餐 120') })
      streams[0].emit({ type: 'delta', text: '好的' })
      w.unmount()
      expect(streams[0].signal.aborted).toBe(false)
      const w2 = await mountView()
      expect(w2.text()).toContain('好的')
      streams[0].emit({ type: 'delta', text: '，已記錄' })
      await flushPromises()
      expect(w2.text()).toContain('好的，已記錄')
      w2.unmount()
    })

    it('回覆中切換對話不中止 fetch，切回後不重複顯示訊息', async () => {
      apiMock.mockImplementation(async (_m: string, path: string) => {
        if (path.startsWith('/v1/conversations/c1/messages'))
          return { items: [m('m2', 'assistant', '已記錄'), m('m1', 'user', '午餐 120')], next: '' }
        if (path === '/v1/conversations/c2') return { id: 'c2', title: '第二個' }
        if (path.startsWith('/v1/conversations/c2/messages')) return { items: [], next: '' }
        if (path === '/v1/conversations/c1') return { id: 'c1', title: '新對話' }
        if (path.startsWith('/v1/events/summary')) return { count: 0, expense_totals: [] }
        return {}
      })
      const w = await mountView()
      await send(w, '午餐 120')
      streams[0].emit({ type: 'user', message: m('m1', 'user', '午餐 120') })
      await testRouter.push('/chat/c2')
      await flushPromises()
      expect(streams[0].signal.aborted).toBe(false)
      expect(w.find('[role="alert"]').exists()).toBe(false)
      streams[0].emit({ type: 'done', message: m('m2', 'assistant', '已記錄'), event_ids: [] })
      streams[0].finish()
      await testRouter.push('/chat/c1')
      await flushPromises()
      expect(w.findAll('.msg').filter((x) => x.text().includes('午餐 120'))).toHaveLength(1)
      expect(w.findAll('.msg').filter((x) => x.text().includes('已記錄'))).toHaveLength(1)
      w.unmount()
    })

    it('對話 A 回覆中可在對話 B 送出', async () => {
      const w = await mountView()
      await send(w, 'A')
      await testRouter.push('/chat/c2')
      await flushPromises()
      expect(box(w).attributes('aria-disabled')).toBeUndefined()
      await send(w, 'B')
      expect(streams.map((s) => s.convId)).toEqual(['c1', 'c2'])
      w.unmount()
    })

    it('載入訊息期間收到 done，回覆仍在清單', async () => {
      let release!: () => void
      const w = await mountView()
      await send(w, '午餐 120')
      streams[0].emit({ type: 'user', message: m('m1', 'user', '午餐 120') })
      await testRouter.push('/chat/c2')
      await flushPromises()
      // 回到 c1 時訊息清單的讀取卡住，期間回覆完成；讀取結果還不含回覆
      apiMock.mockImplementation(async (_m: string, path: string) => {
        if (path.startsWith('/v1/conversations/c1/messages')) {
          await new Promise<void>((r) => (release = r))
          return { items: [m('m1', 'user', '午餐 120')], next: '' }
        }
        if (path === '/v1/conversations/c1') return { id: 'c1', title: '新對話' }
        return {}
      })
      const back = testRouter.push('/chat/c1')
      await flushPromises()
      streams[0].emit({ type: 'done', message: m('m2', 'assistant', '已記錄'), event_ids: [] })
      streams[0].finish()
      release()
      await back
      await flushPromises()
      expect(w.text()).toContain('已記錄')
      w.unmount()
    })

    it('離開時回覆失敗，回來顯示錯誤文字與卡片', async () => {
      const w = await mountView()
      await send(w, '午餐 120')
      await testRouter.push('/chat/c2')
      await flushPromises()
      streams[0].emit({ type: 'error', error: { code: 'internal', message: '暫時無法回應' }, event_ids: ['e9'], shown_event_ids: ['e9'] })
      streams[0].finish()
      await testRouter.push('/chat/c1')
      await flushPromises()
      expect(w.find('[role="alert"]').text()).toContain('暫時無法回應')
      expect(w.findAll('[data-testid="draft-slot"]')).toHaveLength(1)
      w.unmount()
    })

    it('有對話在回覆時新版不接管；只有未送出文字時不擋', async () => {
      setBusySource(() => anyReplying.value || uploadingAny.value)
      document.body.innerHTML = ''
      const w = await mountView()
      await typeInto(w, '還沒送出')
      ;(box(w).element as HTMLElement).blur()
      expect(isTyping()).toBe(false)
      await w.find('form').trigger('submit')
      await flushPromises()
      ;(document.activeElement as HTMLElement | null)?.blur?.()
      expect(isTyping()).toBe(true)
      streams[0].emit({ type: 'done', message: m('m2', 'assistant', 'ok'), event_ids: [] })
      streams[0].finish()
      await flushPromises()
      ;(document.activeElement as HTMLElement | null)?.blur?.()
      expect(isTyping()).toBe(false)
      w.unmount()
      setBusySource(() => false)
    })
  })

  describe('照片大圖', () => {
    const withPics = (id: string, ids: string[]) => ({ ...m(id, 'user', '午餐'), attachment_ids: ids })

    beforeEach(() => {
      let n = 0
      vi.spyOn(URL, 'createObjectURL').mockImplementation(() => `blob:u${++n}`)
      vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
      const base = apiMock.getMockImplementation()!
      apiMock.mockImplementation(async (method: string, path: string, ...rest: unknown[]) => {
        if (path.startsWith('/v1/conversations/c1/messages'))
          return { items: [withPics('mp', ['p1', 'p2', 'p3'])], next: '' }
        return base(method, path, ...rest)
      })
      history.replaceState({ base: true }, '')
    })
    afterEach(() => {
      vi.restoreAllMocks()
      document.body.innerHTML = ''
    })

    const viewer = (w: Awaited<ReturnType<typeof mountView>>) => w.findComponent(PhotoViewer)
    const picButtons = (w: Awaited<ReturnType<typeof mountView>>) => w.findAll('.pics .pic-btn')

    it('點訊息的第 2 張照片開大圖', async () => {
      const w = await mountView()
      await picButtons(w)[1].trigger('click')
      expect(viewer(w).props()).toMatchObject({ ids: ['p1', 'p2', 'p3'], index: 1 })
      w.unmount()
    })

    it('點預覽開大圖', async () => {
      vi.mocked(upload).mockResolvedValue({ id: 'n1' })
      const w = await mountView()
      const input = w.find('input[type="file"]')
      Object.defineProperty(input.element, 'files', { value: [new File(['x'], 'a.png', { type: 'image/png' })] })
      await input.trigger('change')
      await flushPromises()
      await w.find('.preview .pic-btn').trigger('click')
      expect(viewer(w).props()).toMatchObject({ ids: ['n1'], index: 0 })
      w.unmount()
    })

    it('移除預覽不開大圖', async () => {
      vi.mocked(upload).mockResolvedValue({ id: 'n1' })
      const w = await mountView()
      const input = w.find('input[type="file"]')
      Object.defineProperty(input.element, 'files', { value: [new File(['x'], 'a.png', { type: 'image/png' })] })
      await input.trigger('change')
      await flushPromises()
      await w.find('.preview .remove').trigger('click')
      expect(viewer(w).props('index')).toBeNull()
      w.unmount()
    })

    it('載入失敗的照片不開大圖', async () => {
      vi.mocked(apiBlob).mockRejectedValueOnce(new Error('boom'))
      const w = await mountView()
      await flushPromises()
      await picButtons(w)[0].trigger('click')
      expect(viewer(w).props('index')).toBeNull()
      w.unmount()
    })

    it('開著預覽組時送出訊息，大圖關閉', async () => {
      vi.mocked(upload).mockResolvedValue({ id: 'n1' })
      sendMock.mockImplementation(async (_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
        on({ type: 'user', message: withPics('u1', ['n1']) })
      })
      const w = await mountView()
      const input = w.find('input[type="file"]')
      Object.defineProperty(input.element, 'files', { value: [new File(['x'], 'a.png', { type: 'image/png' })] })
      await input.trigger('change')
      await flushPromises()
      await w.find('.preview .pic-btn').trigger('click')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(viewer(w).props('index')).toBeNull()
      w.unmount()
    })

    it('切換對話時關閉', async () => {
      const w = await mountView()
      await picButtons(w)[0].trigger('click')
      await testRouter.push('/chat/c2')
      await flushPromises()
      expect(viewer(w).props('index')).toBeNull()
      w.unmount()
    })

    it('開著時串流不自動捲到底', async () => {
      let emit!: (e: ChatEvent) => void
      sendMock.mockImplementation(
        (_id: string, _b: unknown, on: (e: ChatEvent) => void) =>
          new Promise<void>(() => {
            emit = on
          }),
      )
      const w = await mountView()
      await send(w, 'hi')
      const el = w.find('.messages').element as HTMLElement
      Object.defineProperty(el, 'scrollHeight', { value: 5000, configurable: true })
      el.scrollTop = 0
      await picButtons(w)[0].trigger('click')
      emit({ type: 'delta', text: '好' })
      await flushPromises()
      expect(el.scrollTop).toBe(0)
      w.unmount()
    })

    it('按返回只關閉大圖', async () => {
      const w = await mountView()
      await picButtons(w)[0].trigger('click')
      expect(typeof history.state?.photoViewer).toBe('string')
      expect(history.state?.base).toBe(true)
      window.dispatchEvent(new PopStateEvent('popstate', { state: { base: true } }))
      await flushPromises()
      expect(viewer(w).props('index')).toBeNull()
      expect(testRouter.currentRoute.value.path).toBe('/chat/c1')
      w.unmount()
    })

    it('用關閉按鈕關閉會退掉瀏覽紀錄', async () => {
      const back = vi.spyOn(history, 'back').mockImplementation(() => {})
      const w = await mountView()
      await picButtons(w)[0].trigger('click')
      viewer(w).vm.$emit('update:index', null)
      await flushPromises()
      expect(viewer(w).props('index')).toBeNull()
      expect(back).toHaveBeenCalledTimes(1)
      w.unmount()
    })

    async function addPreview(w: Awaited<ReturnType<typeof mountView>>) {
      const input = w.find('input[type="file"]')
      Object.defineProperty(input.element, 'files', { value: [new File(['x'], 'a.png', { type: 'image/png' })] })
      await input.trigger('change')
      await flushPromises()
    }

    it('開著預覽大圖時送出：退掉瀏覽紀錄，關閉後捲到底', async () => {
      const back = vi.spyOn(history, 'back').mockImplementation(() => {})
      vi.mocked(upload).mockResolvedValue({ id: 'n1' })
      let emit!: (e: ChatEvent) => void
      sendMock.mockImplementation(
        (_id: string, _b: unknown, on: (e: ChatEvent) => void) =>
          new Promise<void>(() => {
            emit = on
          }),
      )
      const w = await mountView()
      await addPreview(w)
      await typeInto(w, '午餐')
      await w.find('form').trigger('submit')
      const el = w.find('.messages').element as HTMLElement
      Object.defineProperty(el, 'scrollHeight', { value: 5000, configurable: true })
      el.scrollTop = 0
      el.dispatchEvent(new Event('scroll'))
      await w.find('.preview .pic-btn').trigger('click')
      emit({ type: 'user', message: withPics('u1', ['n1']) })
      await flushPromises()
      expect(viewer(w).props('index')).toBeNull()
      expect(back).toHaveBeenCalledTimes(1)
      emit({ type: 'delta', text: '好' })
      await flushPromises()
      expect(el.scrollTop).toBe(5000)
      w.unmount()
    })

    it('關閉大圖後，串流恢復捲到底', async () => {
      vi.spyOn(history, 'back').mockImplementation(() => {})
      let emit!: (e: ChatEvent) => void
      sendMock.mockImplementation(
        (_id: string, _b: unknown, on: (e: ChatEvent) => void) =>
          new Promise<void>(() => {
            emit = on
          }),
      )
      const w = await mountView()
      await send(w, 'hi')
      const el = w.find('.messages').element as HTMLElement
      Object.defineProperty(el, 'scrollHeight', { value: 5000, configurable: true })
      await picButtons(w)[0].trigger('click')
      viewer(w).vm.$emit('update:index', null)
      await flushPromises()
      el.scrollTop = 0
      emit({ type: 'delta', text: '好' })
      await flushPromises()
      expect(el.scrollTop).toBe(5000)
      w.unmount()
    })

    it('送出時預覽換成訊息縮圖，不重新下載也不釋放', async () => {
      vi.mocked(upload).mockResolvedValue({ id: 'n9' })
      sendMock.mockImplementation(async (_id: string, _b: unknown, on: (e: ChatEvent) => void) => {
        on({ type: 'user', message: withPics('u9', ['n9']) })
      })
      const w = await mountView()
      await addPreview(w)
      vi.mocked(apiBlob).mockClear()
      vi.mocked(URL.revokeObjectURL).mockClear()
      await typeInto(w, '午餐')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(w.findAll('.pics .pic-btn')).toHaveLength(4)
      expect(apiBlob).not.toHaveBeenCalled()
      expect(URL.revokeObjectURL).not.toHaveBeenCalled()
      w.unmount()
    })

    it('關閉後焦點回到點開的縮圖', async () => {
      vi.spyOn(history, 'back').mockImplementation(() => {})
      const w = await mountView()
      const btn = picButtons(w)[1]
      await btn.trigger('click')
      await flushPromises()
      viewer(w).vm.$emit('update:index', null)
      await flushPromises()
      expect(document.activeElement).toBe(btn.element)
      w.unmount()
    })

    it('大圖開著時換頁（router.replace 帶走了 state）：卸載不退瀏覽紀錄', async () => {
      const back = vi.spyOn(history, 'back').mockImplementation(() => {})
      const w = await mountView()
      await picButtons(w)[0].trigger('click')
      // 模擬 vue-router 的 replace：網址換了，但合併了目前的 state（含 photoViewer）
      history.replaceState({ ...history.state }, '', '/login?reason=expired')
      w.unmount()
      expect(back).not.toHaveBeenCalled()
      history.replaceState({ base: true }, '', '/')
    })

    it('大圖開著時切換對話：不退瀏覽紀錄', async () => {
      const back = vi.spyOn(history, 'back').mockImplementation(() => {})
      const w = await mountView()
      await picButtons(w)[0].trigger('click')
      await testRouter.push('/chat/c2')
      await flushPromises()
      expect(viewer(w).props('index')).toBeNull()
      expect(back).not.toHaveBeenCalled()
      w.unmount()
    })
  })
})

describe('ChatView 食品引用顯示', () => {
  it('user message renders mention underlined, ai message not parsed', async () => {
    const mark = '[無糖豆漿 · 統一](food:0b6c1f3e-1111-4222-8333-444455556666)'
    apiMock.mockReset()
    apiMock.mockImplementation(async (_method: string, path: string) => {
      if (path.startsWith('/v1/conversations/c1/messages'))
        return { items: [m('m1', 'user', `早餐一杯 ${mark} 跟一杯豆漿`), m('m2', 'assistant', `好的 ${mark}`)], next: '' }
      if (path === '/v1/conversations/c1') return { id: 'c1', title: '新對話' }
      if (path.startsWith('/v1/events/summary')) return { count: 0, expense_totals: [] }
      return {}
    })
    const w = await mountView()
    const user = w.find('.bubble.user')
    const mentions = user.findAll('.mention')
    expect(mentions).toHaveLength(1)
    expect(mentions[0].text()).toBe('無糖豆漿 · 統一')
    expect(user.text()).toBe('早餐一杯 無糖豆漿 · 統一 跟一杯豆漿')
    // 範本換行不產生多餘空白（訊息以 pre-wrap 顯示）
    expect(user.find('.plain').element.textContent).toBe('早餐一杯 無糖豆漿 · 統一 跟一杯豆漿')
    expect(user.text()).not.toContain('food:')
    // AI 訊息不解析標記
    expect(w.find('.bubble.ai .mention').exists()).toBe(false)
  })
})
