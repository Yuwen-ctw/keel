import { describe, expect, it } from 'vitest'
import { mentionDisplay, mentionQuery } from './mention'

describe('mentionQuery', () => {
  it('游標前同一行最後一個 @ 之後為關鍵字', () => {
    const s = '早餐一杯@統一豆'
    expect(mentionQuery(s, s.length)).toEqual({ start: 4, query: '統一豆' })
  })
  it('只打 @ 不觸發', () => {
    expect(mentionQuery('@', 1)).toBeNull()
  })
  it('@ 到游標之間有空白不觸發', () => {
    expect(mentionQuery('@a b', 4)).toBeNull()
  })
  it('超過 20 字不觸發', () => {
    const s = '@' + '豆'.repeat(21)
    expect(mentionQuery(s, s.length)).toBeNull()
    const ok = '@' + '豆'.repeat(20)
    expect(mentionQuery(ok, ok.length)?.query).toBe('豆'.repeat(20))
  })
  it('只看游標之前的文字', () => {
    expect(mentionQuery('@豆漿 加糖', 3)).toEqual({ start: 0, query: '豆漿' })
    expect(mentionQuery('@豆漿 加糖', 6)).toBeNull()
  })
  it('換行後的文字不屬於前一行的 @', () => {
    expect(mentionQuery('@豆\n漿', 4)).toBeNull()
  })
  it('沒有 @ 時為 null', () => {
    expect(mentionQuery('豆漿', 2)).toBeNull()
  })
})

describe('mentionDisplay', () => {
  it('名稱 · 品牌；沒有品牌只有名稱', () => {
    expect(mentionDisplay({ name: '無糖豆漿', brand: '統一' })).toBe('無糖豆漿 · 統一')
    expect(mentionDisplay({ name: '豆漿', brand: '' })).toBe('豆漿')
    expect(mentionDisplay({ name: '豆漿' })).toBe('豆漿')
  })
})
