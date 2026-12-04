import { describe, expect, it, vi } from 'vitest'

const resetReplies = vi.fn()
vi.mock('./chatReplies', () => ({ resetReplies: () => resetReplies() }))
import { reapplyState, requestReapply } from './reapplyQueue'
import { resetSession } from './session'
import { peekCache } from './queryCache'
import { currentGeneration, writeQueryCache } from './queryStore'

describe('resetSession', () => {
  it('清空套用詢問佇列（上一位使用者的食品不留下）', () => {
    void requestReapply(['f1', 'f2'])
    resetSession()
    expect(reapplyState.queue).toEqual([])
    expect(reapplyState.current).toBeNull()
  })

  it('中止並清空所有對話的回覆狀態', () => {
    resetSession()
    expect(resetReplies).toHaveBeenCalled()
  })

  it('清掉查詢快取', () => {
    writeQueryCache('/v1/cached', { n: 1 }, currentGeneration())
    expect(peekCache('/v1/cached')).toEqual({ n: 1 })
    resetSession()
    expect(peekCache('/v1/cached')).toBeUndefined()
  })
})
