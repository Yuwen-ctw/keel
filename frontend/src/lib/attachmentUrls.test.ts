import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'

vi.mock('./api', async (orig) => ({ ...(await orig<typeof import('./api')>()), apiBlob: vi.fn() }))

import { apiBlob } from './api'
import { acquireAttachment, attachmentFailed, releaseAttachment } from './attachmentUrls'

let seq = 0
// 快取是模組層級的狀態，每個測試用不同的 id 避免互相影響
const nextId = () => `att-${++seq}`

describe('attachmentUrls', () => {
  beforeEach(() => {
    vi.mocked(apiBlob).mockReset().mockResolvedValue(new Blob(['x']))
    let n = 0
    vi.spyOn(URL, 'createObjectURL').mockImplementation(() => `blob:url-${++n}`)
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  })
  afterEach(() => vi.restoreAllMocks())

  it('同一個 id 取兩次只下載一次', async () => {
    const id = nextId()
    const a = acquireAttachment(id)
    const b = acquireAttachment(id)
    await flushPromises()
    expect(apiBlob).toHaveBeenCalledTimes(1)
    expect(apiBlob).toHaveBeenCalledWith(`/v1/attachments/${id}`)
    expect(a.url).toBe(b.url)
    expect(a.url.value).toBe('blob:url-1')
  })

  it('全部釋放後才 revoke', async () => {
    const id = nextId()
    acquireAttachment(id)
    acquireAttachment(id)
    await flushPromises()
    releaseAttachment(id)
    expect(URL.revokeObjectURL).not.toHaveBeenCalled()
    releaseAttachment(id)
    expect(URL.revokeObjectURL).toHaveBeenCalledTimes(1)
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:url-1')
  })

  it('下載完成前就釋放：完成時立刻 revoke，不保留登記', async () => {
    const id = nextId()
    let finish!: (b: Blob) => void
    vi.mocked(apiBlob).mockImplementation(() => new Promise((r) => (finish = r)))
    acquireAttachment(id)
    releaseAttachment(id)
    finish(new Blob(['x']))
    await flushPromises()
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:url-1')
    vi.mocked(apiBlob).mockResolvedValue(new Blob(['y']))
    acquireAttachment(id)
    expect(apiBlob).toHaveBeenCalledTimes(2)
  })

  it('載入失敗時 failed 為 true', async () => {
    const id = nextId()
    vi.mocked(apiBlob).mockRejectedValue(new Error('boom'))
    const e = acquireAttachment(id)
    await flushPromises()
    expect(e.failed.value).toBe(true)
    expect(e.url.value).toBeNull()
    expect(attachmentFailed(id)).toBe(true)
  })

  it('建立網址失敗時視為載入失敗', async () => {
    const id = nextId()
    vi.mocked(URL.createObjectURL).mockImplementation(() => {
      throw new Error('unsupported')
    })
    const e = acquireAttachment(id)
    await flushPromises()
    expect(e.failed.value).toBe(true)
  })

  it('沒有登記的 id 不算失敗', () => {
    expect(attachmentFailed(nextId())).toBe(false)
  })

  it('釋放到歸零後再取會重新下載', async () => {
    const id = nextId()
    acquireAttachment(id)
    await flushPromises()
    releaseAttachment(id)
    acquireAttachment(id)
    await flushPromises()
    expect(apiBlob).toHaveBeenCalledTimes(2)
  })
})
