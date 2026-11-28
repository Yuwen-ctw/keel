import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick } from 'vue'
import { flushPromises } from '@vue/test-utils'

vi.mock('./api', async (orig) => ({ ...(await orig<typeof import('./api')>()), api: vi.fn() }))
import { api } from './api'
import { useFoodSearch } from './useFoodSearch'
import type { Food } from './diet'

const mocked = vi.mocked(api)
const food = (id: string): Food => ({ id, name: `食品${id}` }) as Food

// 依序回應的請求：每個呼叫取得一個可手動完成的 promise
function deferredCalls() {
  const pending: { path: string; resolve: (v: unknown) => void; reject: (e: unknown) => void }[] = []
  mocked.mockImplementation(
    (_m: string, path: string) =>
      new Promise((resolve, reject) => {
        pending.push({ path, resolve, reject })
      }) as never,
  )
  return pending
}

function setup(emptyQuery: 'none' | 'list' = 'none') {
  const scope = effectScope()
  const s = scope.run(() => useFoodSearch({ pageSize: 2, scope: () => 'all', emptyQuery }))!
  return { s, scope }
}

describe('useFoodSearch', () => {
  beforeEach(() => {
    mocked.mockReset()
    vi.useFakeTimers()
  })
  afterEach(() => vi.useRealTimers())

  it('輸入後 250ms 查第一頁，hasMore 時載入更多以目前筆數為 offset 追加', async () => {
    const calls = deferredCalls()
    const { s, scope } = setup()
    s.q.value = '蝦'
    await nextTick()
    vi.advanceTimersByTime(249)
    expect(calls).toHaveLength(0)
    vi.advanceTimersByTime(1)
    expect(calls[0].path).toBe('/v1/diet/foods?q=%E8%9D%A6&limit=2&scope=all')
    calls[0].resolve({ foods: [food('1'), food('2')], has_more: true })
    await flushPromises()
    expect(s.items.value.map((f) => f.id)).toEqual(['1', '2'])
    expect(s.hasMore.value).toBe(true)
    const more = s.loadMore()
    expect(calls[1].path).toBe('/v1/diet/foods?q=%E8%9D%A6&limit=2&offset=2&scope=all')
    calls[1].resolve({ foods: [food('3')], has_more: false })
    await more
    expect(s.items.value.map((f) => f.id)).toEqual(['1', '2', '3'])
    expect(s.hasMore.value).toBe(false)
    scope.stop()
  })

  it('兩頁重複的 id 只保留一筆', async () => {
    const calls = deferredCalls()
    const { s, scope } = setup()
    s.q.value = '蝦'
    await nextTick()
    vi.advanceTimersByTime(250)
    calls[0].resolve({ foods: [food('1'), food('2')], has_more: true })
    await flushPromises()
    const more = s.loadMore()
    calls[1].resolve({ foods: [food('2'), food('3')], has_more: false })
    await more
    expect(s.items.value.map((f) => f.id)).toEqual(['1', '2', '3'])
    scope.stop()
  })

  it('改關鍵字後舊的下一頁回來不追加', async () => {
    const calls = deferredCalls()
    const { s, scope } = setup()
    s.q.value = '蝦'
    await nextTick()
    vi.advanceTimersByTime(250)
    calls[0].resolve({ foods: [food('1'), food('2')], has_more: true })
    await flushPromises()
    const more = s.loadMore()
    s.q.value = '雞'
    await nextTick()
    vi.advanceTimersByTime(250)
    calls[2].resolve({ foods: [food('9')], has_more: false })
    await flushPromises()
    calls[1].resolve({ foods: [food('3')], has_more: false })
    await more
    await flushPromises()
    expect(s.items.value.map((f) => f.id)).toEqual(['9'])
    expect(s.hasMore.value).toBe(false)
    scope.stop()
  })

  it('只有空白的關鍵字（emptyQuery none）不發請求並清空', async () => {
    const calls = deferredCalls()
    const { s, scope } = setup()
    s.q.value = '蝦'
    await nextTick()
    vi.advanceTimersByTime(250)
    calls[0].resolve({ foods: [food('1')], has_more: false })
    await flushPromises()
    s.q.value = '   '
    await nextTick()
    vi.advanceTimersByTime(250)
    await flushPromises()
    expect(calls).toHaveLength(1)
    expect(s.items.value).toEqual([])
    scope.stop()
  })

  it('emptyQuery list 時空白關鍵字也查（不帶 q）', async () => {
    const calls = deferredCalls()
    const { s, scope } = setup('list')
    void s.reload()
    expect(calls[0].path).toBe('/v1/diet/foods?limit=2&scope=all')
    scope.stop()
  })

  it('載入更多失敗保留已載入結果並設 loadMoreError，再呼叫可成功', async () => {
    const calls = deferredCalls()
    const { s, scope } = setup()
    s.q.value = '蝦'
    await nextTick()
    vi.advanceTimersByTime(250)
    calls[0].resolve({ foods: [food('1'), food('2')], has_more: true })
    await flushPromises()
    const fail = s.loadMore()
    calls[1].reject(new Error('連線中斷'))
    await fail
    expect(s.items.value.map((f) => f.id)).toEqual(['1', '2'])
    expect(s.loadMoreError.value).toBe('連線失敗，請稍後再試')
    expect(s.hasMore.value).toBe(true)
    const ok = s.loadMore()
    expect(s.loadMoreError.value).toBe('')
    calls[2].resolve({ foods: [food('3')], has_more: false })
    await ok
    expect(s.items.value.map((f) => f.id)).toEqual(['1', '2', '3'])
    scope.stop()
  })

  it('loadingMore 中再呼叫 loadMore 不發第二個請求', async () => {
    const calls = deferredCalls()
    const { s, scope } = setup()
    s.q.value = '蝦'
    await nextTick()
    vi.advanceTimersByTime(250)
    calls[0].resolve({ foods: [food('1'), food('2')], has_more: true })
    await flushPromises()
    void s.loadMore()
    expect(s.loadingMore.value).toBe(true)
    void s.loadMore()
    expect(calls).toHaveLength(2)
    scope.stop()
  })

  it('關鍵字改了、尚未重查前不提供載入更多', async () => {
    const calls = deferredCalls()
    const { s, scope } = setup()
    s.q.value = '蝦'
    await nextTick()
    vi.advanceTimersByTime(250)
    calls[0].resolve({ foods: [food('1'), food('2')], has_more: true })
    await flushPromises()
    expect(s.hasMore.value).toBe(true)
    s.q.value = '蝦仁'
    await nextTick()
    expect(s.pending.value).toBe(true)
    expect(s.hasMore.value).toBe(false)
    await s.loadMore()
    expect(calls).toHaveLength(1)
    vi.advanceTimersByTime(250)
    expect(s.pending.value).toBe(false)
    scope.stop()
  })

  it('下一頁的 offset 以伺服器回傳的筆數累計，不受去重影響', async () => {
    const calls = deferredCalls()
    const { s, scope } = setup()
    s.q.value = '蝦'
    await nextTick()
    vi.advanceTimersByTime(250)
    calls[0].resolve({ foods: [food('1'), food('2')], has_more: true })
    await flushPromises()
    const a = s.loadMore()
    calls[1].resolve({ foods: [food('2'), food('3')], has_more: true })
    await a
    expect(s.items.value).toHaveLength(3)
    void s.loadMore()
    expect(calls[2].path).toContain('offset=4')
    scope.stop()
  })
})
