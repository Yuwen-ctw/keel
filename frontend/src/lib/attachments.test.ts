import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { discardAttachment } from './attachments'

describe('discardAttachment', () => {
  const fetchMock = vi.fn()
  beforeEach(() => {
    fetchMock.mockReset()
    vi.stubGlobal('fetch', fetchMock)
  })
  afterEach(() => vi.unstubAllGlobals())

  it('呼叫 DELETE', async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204 }))
    discardAttachment('a1')
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalled())
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/attachments/a1')
    expect(init.method).toBe('DELETE')
  })

  it('失敗不拋錯', async () => {
    const unhandled = vi.fn()
    process.on('unhandledRejection', unhandled)
    fetchMock.mockRejectedValue(new TypeError('Failed to fetch'))
    expect(() => discardAttachment('a1')).not.toThrow()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalled())
    await new Promise((r) => setTimeout(r, 10))
    process.off('unhandledRejection', unhandled)
    expect(unhandled).not.toHaveBeenCalled()
  })
})
