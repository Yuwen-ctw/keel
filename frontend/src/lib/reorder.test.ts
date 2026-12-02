import { describe, expect, it } from 'vitest'
import { moveId } from './reorder'

describe('moveId', () => {
  it('往後移', () => {
    expect(moveId(['a', 'b', 'c'], 0, 2)).toEqual(['b', 'c', 'a'])
  })
  it('往前移', () => {
    expect(moveId(['a', 'b', 'c'], 2, 0)).toEqual(['c', 'a', 'b'])
  })
  it('位置不變時回傳內容相同的新陣列', () => {
    const ids = ['a', 'b']
    const got = moveId(ids, 1, 1)
    expect(got).toEqual(['a', 'b'])
    expect(got).not.toBe(ids)
  })
})
