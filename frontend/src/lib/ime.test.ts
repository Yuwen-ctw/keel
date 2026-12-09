import { describe, expect, it } from 'vitest'
import { isImeKeyEvent } from './ime'

describe('isImeKeyEvent', () => {
  it('組字中的按鍵屬於輸入法', () => {
    expect(isImeKeyEvent(new KeyboardEvent('keydown', { key: 'Enter', isComposing: true }))).toBe(true)
  })
  it('Safari 在 compositionend 之後送出的確認鍵（keyCode 229）屬於輸入法', () => {
    expect(isImeKeyEvent(new KeyboardEvent('keydown', { key: 'Enter', keyCode: 229 }))).toBe(true)
  })
  it('一般按鍵不屬於輸入法', () => {
    expect(isImeKeyEvent(new KeyboardEvent('keydown', { key: 'Enter', keyCode: 13 }))).toBe(false)
  })
})
