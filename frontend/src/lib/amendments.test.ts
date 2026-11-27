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
})
