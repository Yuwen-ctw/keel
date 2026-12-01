import { describe, expect, it, vi } from 'vitest'

const resetReplies = vi.fn()
vi.mock('./chatReplies', () => ({ resetReplies: () => resetReplies() }))
import { reapplyState, requestReapply } from './reapplyQueue'
import { resetSession } from './session'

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
})
