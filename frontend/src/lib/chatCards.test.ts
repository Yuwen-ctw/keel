import { describe, expect, it } from 'vitest'
import { lastOccurrence } from './chatCards'
import type { Message } from './chatTypes'

const m = (id: string, event_ids: string[]) => ({ id, event_ids }) as Message

describe('lastOccurrence', () => {
  it('同一事件在兩則訊息時只歸最後一則', () => {
    const owner = lastOccurrence([m('a', ['e1', 'e2']), m('b', ['e1'])])
    expect(owner.get('e1')).toBe('b')
    expect(owner.get('e2')).toBe('a')
  })

  it('沒有事件的訊息不影響結果', () => {
    const owner = lastOccurrence([m('a', ['e1']), m('b', []), { id: 'c' } as Message])
    expect(owner.get('e1')).toBe('a')
    expect(owner.size).toBe(1)
  })
})
