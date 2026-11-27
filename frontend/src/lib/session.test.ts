import { describe, expect, it } from 'vitest'
import { reapplyState, requestReapply } from './reapplyQueue'
import { resetSession } from './session'

describe('resetSession', () => {
  it('清空套用詢問佇列（上一位使用者的食品不留下）', () => {
    void requestReapply(['f1', 'f2'])
    resetSession()
    expect(reapplyState.queue).toEqual([])
    expect(reapplyState.current).toBeNull()
  })
})
