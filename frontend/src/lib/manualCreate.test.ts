import { beforeEach, describe, expect, it, vi } from 'vitest'

const apiMock = vi.fn()
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import { ApiError } from './api'
import { isFormError, STALE_MESSAGE, useManualCreate, type ManualBody } from './manualCreate'

const body = (note: string): ManualBody => ({ kind: 'general', occurred_on: '2026-11-30', note, payload: { finance: {} } })
const evt = { id: 'x' }
const ok = (created: boolean) => async () => ({ created, event: evt })
const ids = () => apiMock.mock.calls.map((c) => c[2].id)

describe('useManualCreate', () => {
  beforeEach(() => {
    apiMock.mockReset()
  })

  it('建立成功後下一次使用新 ID', async () => {
    apiMock.mockImplementation(ok(true))
    const m = useManualCreate<string>()
    expect(await m.submit(body('a'), 's')).toBe('created')
    expect(await m.submit(body('a'), 's')).toBe('created')
    expect(apiMock.mock.calls.map((c) => `${c[0]} ${c[1]}`)).toEqual(['POST /v1/events/manual', 'POST /v1/events/manual'])
    expect(ids()[0]).not.toBe(ids()[1])
    expect(apiMock.mock.calls[0][2]).toMatchObject({ kind: 'general', occurred_on: '2026-11-30', note: 'a' })
  })

  it('網路錯誤後重試沿用 ID', async () => {
    apiMock.mockRejectedValueOnce(new Error('net')).mockImplementation(ok(true))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 'snap')).rejects.toThrow('net')
    expect(m.restore.value).toBe('snap')
    expect(await m.submit(body('a'), 'snap')).toBe('created')
    expect(ids()[0]).toBe(ids()[1])
    expect(m.restore.value).toBeNull()
  })

  it('回應遺失後內容相同：created false 視為成功', async () => {
    apiMock.mockRejectedValueOnce(new Error('net')).mockImplementation(ok(false))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 's')).rejects.toThrow()
    expect(await m.submit(body('a'), 's')).toBe('created')
  })

  it('回應遺失後內容不同：回 stale', async () => {
    apiMock.mockRejectedValueOnce(new Error('net')).mockImplementation(ok(false))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 's')).rejects.toThrow()
    expect(await m.submit(body('b'), 's')).toBe('stale')
    expect(STALE_MESSAGE).toBe('上一次的內容已儲存，請在紀錄上修改')
    // stale 後已重設：下一次送出使用新 ID，且 created 為 false 也不再判為 stale
    expect(await m.submit(body('b'), 's')).toBe('created')
    expect(ids()[2]).not.toBe(ids()[0])
  })

  it('400 後沿用 ID，之後只有新內容送達（沒有不確定的先前內容）判為 created', async () => {
    apiMock.mockRejectedValueOnce(new ApiError(400, 'invalid', '錯')).mockImplementation(ok(false))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 's')).rejects.toThrow('錯')
    expect(m.restore.value).toBeNull()
    expect(await m.submit(body('b'), 's')).toBe('created')
    expect(ids()[0]).toBe(ids()[1])
  })

  it('ID 已被使用時換新 ID，並清空已送內容與恢復內容', async () => {
    apiMock
      .mockRejectedValueOnce(new Error('net'))
      .mockRejectedValueOnce(new ApiError(409, 'conflict', '這個 ID 已被使用'))
      .mockImplementation(ok(false))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 's')).rejects.toThrow('net')
    expect(m.restore.value).toBe('s')
    await expect(m.submit(body('a'), 's')).rejects.toThrow('這個 ID 已被使用')
    expect(m.restore.value).toBeNull()
    expect(await m.submit(body('b'), 's')).toBe('created')
    expect(ids()[2]).not.toBe(ids()[0])
  })

  it('網路錯誤設定 restore，之後 400 清為 null', async () => {
    apiMock.mockRejectedValueOnce(new Error('net')).mockRejectedValueOnce(new ApiError(400, 'invalid', '錯'))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 's')).rejects.toThrow('net')
    expect(m.restore.value).toBe('s')
    await expect(m.submit(body('a'), 's')).rejects.toThrow('錯')
    expect(m.restore.value).toBeNull()
  })

  it('其他 conflict 保留 ID 並移除被拒內容', async () => {
    apiMock.mockRejectedValueOnce(new ApiError(409, 'conflict', '引用的項目已被刪除，請重新整理後再試')).mockImplementation(ok(true))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 's')).rejects.toThrow()
    expect(m.restore.value).toBeNull()
    await m.submit(body('a'), 's')
    expect(ids()[0]).toBe(ids()[1])
  })

  it('網路錯誤 A、表單錯誤 B 後 created false 的 C：仍有不確定的 A，判為 stale', async () => {
    apiMock
      .mockRejectedValueOnce(new Error('net'))
      .mockRejectedValueOnce(new ApiError(400, 'invalid', '錯'))
      .mockImplementation(ok(false))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 's')).rejects.toThrow('net')
    await expect(m.submit(body('b'), 's')).rejects.toThrow('錯')
    expect(await m.submit(body('c'), 's')).toBe('stale')
  })

  it('表單錯誤後改送另一份內容且 created false：沒有不確定的先前內容，判為 created', async () => {
    apiMock.mockRejectedValueOnce(new ApiError(400, 'invalid', '錯')).mockImplementation(ok(false))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 's')).rejects.toThrow('錯')
    expect(await m.submit(body('a2'), 's')).toBe('created')
  })

  it('不確定錯誤後重試期間 restore 為 null，再次不確定錯誤則為新的 snapshot', async () => {
    let reject!: (e: unknown) => void
    apiMock.mockRejectedValueOnce(new Error('net')).mockImplementationOnce(() => new Promise((_, r) => (reject = r)))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 'snapA')).rejects.toThrow('net')
    expect(m.restore.value).toBe('snapA')
    const p = m.submit(body('a'), 'snapA2')
    expect(m.restore.value).toBeNull()
    reject(new Error('net2'))
    await expect(p).rejects.toThrow('net2')
    expect(m.restore.value).toBe('snapA2')
  })

  it('表單錯誤時：先前有不確定內容則保留 restore，否則清為 null', async () => {
    apiMock
      .mockRejectedValueOnce(new Error('net'))
      .mockRejectedValueOnce(new ApiError(400, 'invalid', '錯'))
      .mockRejectedValueOnce(new ApiError(400, 'invalid', '錯'))
    const m = useManualCreate<string>()
    await expect(m.submit(body('a'), 'snapA')).rejects.toThrow('net')
    await expect(m.submit(body('b'), 'snapB')).rejects.toThrow('錯')
    expect(m.restore.value).toBe('snapB')
    const m2 = useManualCreate<string>()
    await expect(m2.submit(body('a'), 'snapA')).rejects.toThrow('錯')
    expect(m2.restore.value).toBeNull()
  })

  it('儲存中不可重複送出', async () => {
    let resolve!: (v: unknown) => void
    apiMock.mockImplementationOnce(() => new Promise((r) => (resolve = r)))
    const m = useManualCreate<string>()
    const p = m.submit(body('a'), 's')
    expect(m.busy.value).toBe(true)
    await expect(m.submit(body('a'), 's')).rejects.toThrow('儲存中')
    expect(apiMock).toHaveBeenCalledTimes(1)
    resolve({ created: true, event: {} })
    await p
    expect(m.busy.value).toBe(false)
  })
})

describe('useManualCreate onSaved', () => {
  beforeEach(() => {
    apiMock.mockReset()
  })

  it('created 與 stale 成功後呼叫，帶 outcome 與 snapshot', async () => {
    apiMock.mockRejectedValueOnce(new Error('net')).mockImplementation(ok(false))
    const onSaved = vi.fn()
    const m = useManualCreate<string>({ onSaved })
    await expect(m.submit(body('a'), 's1')).rejects.toThrow()
    expect(onSaved).not.toHaveBeenCalled()
    await m.submit(body('b'), 's2')
    expect(onSaved).toHaveBeenLastCalledWith('stale', 's2', evt)
    apiMock.mockImplementation(ok(true))
    await m.submit(body('c'), 's3')
    expect(onSaved).toHaveBeenLastCalledWith('created', 's3', evt)
    expect(onSaved).toHaveBeenCalledTimes(2)
  })

  it('各種錯誤都不呼叫', async () => {
    apiMock
      .mockRejectedValueOnce(new ApiError(400, 'invalid', '錯'))
      .mockRejectedValueOnce(new ApiError(409, 'conflict', '這個 ID 已被使用'))
      .mockRejectedValueOnce(new ApiError(500, 'internal', 'x'))
    const onSaved = vi.fn()
    const m = useManualCreate<string>({ onSaved })
    for (let i = 0; i < 3; i++) await expect(m.submit(body('a'), 's')).rejects.toThrow()
    expect(onSaved).not.toHaveBeenCalled()
  })
})

describe('isFormError', () => {
  it('invalid 與非 ID 已被使用的 conflict 是表單錯誤', () => {
    expect(isFormError(new ApiError(400, 'invalid', 'x'))).toBe(true)
    expect(isFormError(new ApiError(409, 'conflict', '資料已變更'))).toBe(true)
  })
  it('ID 已被使用、5xx、429 與非 ApiError 不是', () => {
    expect(isFormError(new ApiError(409, 'conflict', '這個 ID 已被使用'))).toBe(false)
    expect(isFormError(new ApiError(500, 'internal', 'x'))).toBe(false)
    expect(isFormError(new ApiError(429, 'rate_limited', 'x'))).toBe(false)
    expect(isFormError(new TypeError('network'))).toBe(false)
  })
})
