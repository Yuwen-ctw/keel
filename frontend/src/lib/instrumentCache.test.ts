import { beforeEach, describe, expect, it, vi } from 'vitest'

const apiMock = vi.fn()
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import { forgetInstruments, instrumentList, isKnownInstrumentFor, loadInstruments } from './instrumentCache'

const accounts = [
  { id: 'tw', currency: 'TWD' },
  { id: 'us', currency: 'USD' },
]

beforeEach(() => {
  apiMock.mockReset()
  forgetInstruments()
})

describe('instrumentCache', () => {
  it('同時呼叫只送一個請求，讀到後不再請求', async () => {
    apiMock.mockResolvedValue({ items: [{ symbol: 'VT', market: 'US' }] })
    await Promise.all([loadInstruments(), loadInstruments()])
    await loadInstruments()
    expect(apiMock).toHaveBeenCalledTimes(1)
    expect(instrumentList()).toEqual([{ symbol: 'VT', market: 'US' }])
  })

  it('讀取失敗不記住，下次呼叫重讀', async () => {
    apiMock.mockRejectedValueOnce(new Error('boom')).mockResolvedValueOnce({ items: [] })
    await loadInstruments()
    expect(instrumentList()).toBeNull()
    await loadInstruments()
    expect(apiMock).toHaveBeenCalledTimes(2)
    expect(instrumentList()).toEqual([])
  })

  it('清單未知時每個代號都視為已知（不要求新標的欄位）；讀到後依市場判斷', async () => {
    expect(isKnownInstrumentFor(accounts)('us', 'NEW')).toBe(true)
    apiMock.mockResolvedValue({ items: [{ symbol: 'VT', market: 'US' }] })
    await loadInstruments()
    const known = isKnownInstrumentFor(accounts)
    expect(known('us', 'vt')).toBe(true)
    expect(known('tw', 'VT')).toBe(false)
    expect(known('us', 'NEW')).toBe(false)
  })

  it('forgetInstruments 後重新讀取', async () => {
    apiMock.mockResolvedValue({ items: [] })
    await loadInstruments()
    forgetInstruments()
    await loadInstruments()
    expect(apiMock).toHaveBeenCalledTimes(2)
  })
})

describe('instrumentCache 清除與進行中的請求', () => {
  it('請求進行中清除：舊請求完成後不寫回舊清單，下次呼叫重新讀取', async () => {
    let resolveOld!: (v: unknown) => void
    apiMock.mockImplementationOnce(() => new Promise((r) => (resolveOld = r)))
    const old = loadInstruments()
    forgetInstruments()
    apiMock.mockResolvedValueOnce({ items: [{ symbol: 'VT', market: 'US' }, { symbol: '0050', market: 'TW' }] })
    const fresh = loadInstruments()
    expect(apiMock).toHaveBeenCalledTimes(2)
    await fresh
    resolveOld({ items: [{ symbol: 'VT', market: 'US' }] })
    await old
    expect(instrumentList()).toEqual([{ symbol: 'VT', market: 'US' }, { symbol: '0050', market: 'TW' }])
  })

  it('請求進行中清除後沒有再讀取：舊請求完成後清單仍未知', async () => {
    let resolveOld!: (v: unknown) => void
    apiMock.mockImplementationOnce(() => new Promise((r) => (resolveOld = r)))
    const old = loadInstruments()
    forgetInstruments()
    resolveOld({ items: [{ symbol: 'VT', market: 'US' }] })
    await old
    expect(instrumentList()).toBeNull()
  })
})
