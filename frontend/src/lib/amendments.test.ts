import { beforeEach, describe, expect, it, vi } from 'vitest'

const apiMock = vi.fn()
vi.mock('./api', async (orig) => ({
  ...(await orig<typeof import('./api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import { useAmendmentCommit } from './amendments'

const calls = () => apiMock.mock.calls.map((c) => `${c[0]} ${c[1]}`)
const payload = (amount: string) => ({ finance: { amendments: [{ target: 'expense_line', target_id: 'l1', action: 'update', set: { amount } }] } })

describe('useAmendmentCommit', () => {
  beforeEach(() => {
    apiMock.mockReset()
    apiMock.mockImplementation(async (method: string, path: string) => (method === 'POST' && path === '/v1/events' ? { id: 'e1' } : {}))
  })

  it('建立草稿後立即確認', async () => {
    const c = useAmendmentCommit()
    await c.commit('amendment', payload('150'))
    expect(calls()).toEqual(['POST /v1/events', 'POST /v1/events/e1/confirm'])
    expect(apiMock.mock.calls[0][2]).toMatchObject({ kind: 'amendment', note: '', payload: payload('150') })
    await c.abandon()
    expect(calls()).toHaveLength(2)
  })

  it('確認失敗後以相同內容重試，只確認、不再建立草稿', async () => {
    apiMock.mockImplementationOnce(async () => ({ id: 'e1' })).mockRejectedValueOnce(new Error('x'))
    const c = useAmendmentCommit()
    await expect(c.commit('amendment', payload('150'))).rejects.toThrow('x')
    await c.commit('amendment', payload('150'))
    expect(calls()).toEqual(['POST /v1/events', 'POST /v1/events/e1/confirm', 'POST /v1/events/e1/confirm'])
  })

  it('確認失敗後內容不同：先更新草稿再確認', async () => {
    apiMock.mockImplementationOnce(async () => ({ id: 'e1' })).mockRejectedValueOnce(new Error('x'))
    const c = useAmendmentCommit()
    await expect(c.commit('amendment', payload('150'))).rejects.toThrow()
    await c.commit('amendment', payload('160'))
    expect(calls().slice(2)).toEqual(['PUT /v1/events/e1', 'POST /v1/events/e1/confirm'])
    expect(apiMock.mock.calls[2][2].payload).toEqual(payload('160'))
  })

  it('確認失敗後放棄：捨棄保留的草稿，只捨棄一次', async () => {
    apiMock.mockImplementationOnce(async () => ({ id: 'e1' })).mockRejectedValueOnce(new Error('x'))
    const c = useAmendmentCommit()
    await expect(c.commit('amendment', payload('150'))).rejects.toThrow()
    await c.abandon()
    await c.abandon()
    expect(calls().slice(2)).toEqual(['POST /v1/events/e1/discard'])
  })

  it('沒有保留的草稿時放棄不呼叫 API', async () => {
    await useAmendmentCommit().abandon()
    expect(apiMock).not.toHaveBeenCalled()
  })

  it('建立草稿途中放棄：草稿建立後立即捨棄，不確認', async () => {
    let resolvePost!: (v: unknown) => void
    apiMock.mockImplementationOnce(() => new Promise((r) => (resolvePost = r)))
    const c = useAmendmentCommit()
    const p = c.commit('amendment', payload('150'))
    await c.abandon()
    resolvePost({ id: 'e1' })
    await expect(p).rejects.toThrow('已取消')
    expect(calls()).toEqual(['POST /v1/events', 'POST /v1/events/e1/discard'])
  })

  it('確認途中放棄且確認失敗：捨棄草稿', async () => {
    let rejectConfirm!: (e: unknown) => void
    apiMock.mockImplementationOnce(async () => ({ id: 'e1' })).mockImplementationOnce(() => new Promise((_, rej) => (rejectConfirm = rej)))
    const c = useAmendmentCommit()
    const p = c.commit('amendment', payload('150'))
    await Promise.resolve()
    await Promise.resolve()
    await c.abandon()
    rejectConfirm(new Error('x'))
    await expect(p).rejects.toThrow('x')
    expect(calls()).toEqual(['POST /v1/events', 'POST /v1/events/e1/confirm', 'POST /v1/events/e1/discard'])
  })

  it('確認途中放棄但確認成功：照常完成，不捨棄', async () => {
    let resolveConfirm!: (v: unknown) => void
    apiMock.mockImplementationOnce(async () => ({ id: 'e1' })).mockImplementationOnce(() => new Promise((r) => (resolveConfirm = r)))
    const c = useAmendmentCommit()
    const p = c.commit('amendment', payload('150'))
    await Promise.resolve()
    await Promise.resolve()
    await c.abandon()
    resolveConfirm({})
    await expect(p).resolves.toBeUndefined()
    expect(calls()).toEqual(['POST /v1/events', 'POST /v1/events/e1/confirm'])
  })

  it('確認的回應遺失後重試回 conflict：草稿其實已確認，視為成功', async () => {
    const { ApiError } = await import('./api')
    apiMock
      .mockImplementationOnce(async () => ({ id: 'e1' }))
      .mockRejectedValueOnce(new Error('network'))
      .mockRejectedValueOnce(new ApiError(409, 'conflict', '只有草稿可以確認'))
      .mockImplementationOnce(async () => ({ id: 'e1', status: 'confirmed' }))
    const c = useAmendmentCommit()
    await expect(c.commit('amendment', payload('150'))).rejects.toThrow('network')
    await c.commit('amendment', payload('150'))
    expect(calls().slice(2)).toEqual(['POST /v1/events/e1/confirm', 'GET /v1/events/e1'])
    await c.abandon()
    expect(calls()).toHaveLength(4)
  })

  it('重試回 conflict 但草稿不是已確認：照常回報錯誤', async () => {
    const { ApiError } = await import('./api')
    apiMock
      .mockImplementationOnce(async () => ({ id: 'e1' }))
      .mockRejectedValueOnce(new Error('network'))
      .mockRejectedValueOnce(new ApiError(409, 'conflict', '只有草稿可以確認'))
      .mockImplementationOnce(async () => ({ id: 'e1', status: 'discarded' }))
    const c = useAmendmentCommit()
    await expect(c.commit('amendment', payload('150'))).rejects.toThrow('network')
    await expect(c.commit('amendment', payload('150'))).rejects.toThrow('只有草稿可以確認')
  })

  it('確認回應遺失後改了內容：更新回 conflict 且事件已確認，清掉草稿並提示重新開啟', async () => {
    const { ApiError } = await import('./api')
    apiMock
      .mockImplementationOnce(async () => ({ id: 'e1' }))
      .mockRejectedValueOnce(new Error('network'))
      .mockRejectedValueOnce(new ApiError(409, 'conflict', '只有草稿可以修改或作廢'))
      .mockImplementationOnce(async () => ({ id: 'e1', status: 'confirmed' }))
    const c = useAmendmentCommit()
    await expect(c.commit('amendment', payload('150'))).rejects.toThrow('network')
    await expect(c.commit('amendment', payload('160'))).rejects.toThrow('上一次的修改已生效，請重新開啟這筆紀錄再修改')
    expect(calls().slice(2)).toEqual(['PUT /v1/events/e1', 'GET /v1/events/e1'])
    await c.commit('amendment', payload('170'))
    expect(calls().slice(4)).toEqual(['POST /v1/events', 'POST /v1/events/e1/confirm'])
  })

  it('更新內容成功後的確認不算重試：conflict 不另外查詢', async () => {
    const { ApiError } = await import('./api')
    apiMock
      .mockImplementationOnce(async () => ({ id: 'e1' }))
      .mockRejectedValueOnce(new Error('network'))
      .mockImplementationOnce(async () => ({}))
      .mockRejectedValueOnce(new ApiError(409, 'conflict', '修改目標已被作廢'))
    const c = useAmendmentCommit()
    await expect(c.commit('amendment', payload('150'))).rejects.toThrow('network')
    await expect(c.commit('amendment', payload('160'))).rejects.toThrow('修改目標已被作廢')
    expect(calls().slice(2)).toEqual(['PUT /v1/events/e1', 'POST /v1/events/e1/confirm'])
  })
})
