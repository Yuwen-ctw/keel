import { beforeEach, describe, expect, it, vi } from 'vitest'

type Q = typeof import('./reapplyQueue')
let q: Q

beforeEach(async () => {
  vi.resetModules()
  q = await import('./reapplyQueue')
})

describe('reapplyQueue', () => {
  it('重複的 id 只排一次', () => {
    void q.requestReapply(['a', 'b'])
    void q.requestReapply(['b', 'c'])
    expect(q.reapplyState.queue).toEqual(['a', 'b', 'c'])
  })

  it('正在詢問的 id 不重複加入', () => {
    void q.requestReapply(['a'])
    expect(q.takeNext()).toBe('a')
    void q.requestReapply(['a', 'b'])
    expect(q.reapplyState.queue).toEqual(['b'])
  })

  it('Promise 在它的所有 id 處理完才 resolve', async () => {
    void q.requestReapply(['a', 'b'])
    let done = false
    void q.requestReapply(['b', 'c']).then(() => (done = true))
    q.takeNext()
    q.finishCurrent() // a
    q.takeNext()
    q.finishCurrent() // b
    await Promise.resolve()
    expect(done).toBe(false)
    q.takeNext()
    q.finishCurrent() // c
    await Promise.resolve()
    expect(done).toBe(true)
    expect(q.takeNext()).toBeNull()
  })

  it('空陣列立即 resolve', async () => {
    await expect(q.requestReapply([])).resolves.toBeUndefined()
  })
})

describe('resetReapplyQueue', () => {
  it('清空佇列並 resolve 等待者', async () => {
    const p = q.requestReapply(['a'])
    q.resetReapplyQueue()
    await expect(p).resolves.toBeUndefined()
    expect(q.reapplyState.queue).toEqual([])
    expect(q.reapplyState.current).toBeNull()
  })
})
