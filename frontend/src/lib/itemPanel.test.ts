import { beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, ref } from 'vue'

const apiMock = vi.fn()
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
vi.mock('./draftSummary', () => ({ refreshDraftSummary: vi.fn(async () => {}) }))

import { ApiError } from './api'
import { routeItemError, useItemPanel } from './itemPanel'

describe('routeItemError', () => {
  it('同一項回傳欄位', () => {
    const e = new ApiError(400, 'invalid', '錯', 'amendments[1].set.amount')
    expect(routeItemError(e, 'amendments', 1, false, () => null)).toEqual({ field: 'set.amount', message: '錯' })
  })
  it('其他項加第 N 項', () => {
    const e = new ApiError(400, 'invalid', '錯', 'amendments[2]')
    expect(routeItemError(e, 'amendments', 0, false, () => null).message).toBe('第 3 項：錯')
  })
  it('其他項帶描述', () => {
    const e = new ApiError(400, 'invalid', '錯', 'amendments[2].x')
    expect(routeItemError(e, 'amendments', 0, false, (j) => `項${j}`).message).toBe('第 3 項（項2）：錯')
  })
  it('移除後項次換回原本', () => {
    const e = new ApiError(400, 'invalid', '錯', 'amendments[1].target_id')
    expect(routeItemError(e, 'amendments', 1, true, () => null)).toEqual({ message: '第 3 項：錯' })
  })
  it('欄位不符時只回傳訊息', () => {
    expect(routeItemError(new ApiError(400, 'invalid', '錯'), 'amendments', 1, false, () => null)).toEqual({ message: '錯' })
  })
})

function setup(statusAfterLoad = 'draft') {
  const items = ref<unknown[]>([{ a: 1 }, { a: 2 }])
  const ev = ref<any>({ id: 'e1', kind: 'general', status: 'draft', occurred_on: '2026-11-19', note: '', source: { type: 'chat' }, payload: { x: 1 } })
  const load = vi.fn(async () => {
    ev.value = { ...ev.value, status: statusAfterLoad }
    return true
  })
  const onChanged = vi.fn()
  const p = useItemPanel({ eventId: () => 'e1', ev, items: () => items.value, load, onChanged })
  return { items, ev, load, onChanged, p }
}

describe('useItemPanel', () => {
  beforeEach(() => apiMock.mockReset())

  it('內容與開啟時不同時不送 PUT 並關閉', async () => {
    const { items, p } = setup()
    p.openAt(0)
    expect(p.open.value).toBe(true)
    // 不經 watcher 先改內容再直接儲存
    items.value = [{ a: 9 }]
    await p.put({ y: 2 }, false)
    expect(apiMock).not.toHaveBeenCalled()
    expect(p.open.value).toBe(false)
  })

  it('items 變動且與開啟時不同時自動關閉', async () => {
    const { items, p } = setup()
    p.openAt(1)
    items.value = [{ a: 3 }]
    await nextTick()
    expect(p.open.value).toBe(false)
  })

  it('成功後關閉並重新讀取、通知', async () => {
    apiMock.mockResolvedValue({})
    const { p, load, onChanged } = setup()
    p.openAt(0)
    await p.put({ y: 2 }, false)
    expect(apiMock).toHaveBeenCalledWith('PUT', '/v1/events/e1', {
      kind: 'general',
      occurred_on: '2026-11-19',
      note: '',
      source: { type: 'chat' },
      payload: { y: 2 },
    })
    expect(p.open.value).toBe(false)
    expect(load).toHaveBeenCalled()
    expect(onChanged).toHaveBeenCalledWith('draft')
  })

  it('conflict 且已非草稿時關閉並通知', async () => {
    apiMock.mockRejectedValueOnce(new ApiError(409, 'conflict', '衝突'))
    const { p, onChanged } = setup('confirmed')
    p.openAt(0)
    await p.put({ y: 2 }, false)
    expect(p.open.value).toBe(false)
    expect(onChanged).toHaveBeenCalledWith('confirmed')
    expect(p.error.value).toBeNull()
  })

  it('conflict 仍是草稿時存入錯誤', async () => {
    apiMock.mockRejectedValueOnce(new ApiError(409, 'conflict', '衝突'))
    const { p } = setup()
    p.openAt(0)
    await p.put({ y: 2 }, true)
    expect(p.open.value).toBe(true)
    expect(p.error.value?.code).toBe('conflict')
    expect(p.removed.value).toBe(true)
  })

  it('儲存中不可關閉', async () => {
    let release!: () => void
    apiMock.mockReturnValue(new Promise<void>((r) => (release = r)))
    const { p } = setup()
    p.openAt(0)
    const pending = p.put({ y: 2 }, false)
    expect(p.saving.value).toBe(true)
    p.setOpen(false)
    expect(p.open.value).toBe(true)
    release()
    await pending
    expect(p.saving.value).toBe(false)
  })
})
