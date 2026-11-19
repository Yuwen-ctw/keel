import { afterEach, describe, expect, it } from 'vitest'
import { ApiError } from './api'
import { clearNotice, errorMessage, notice, showError } from './notice'

describe('notice', () => {
  afterEach(clearNotice)

  it('ApiError 顯示後端訊息原文', () => {
    showError(new ApiError(400, 'invalid', '金額不正確'))
    expect(notice.value).toBe('金額不正確')
  })

  it('非 ApiError（如瀏覽器英文網路錯誤）改顯示中文', () => {
    showError(new TypeError('Failed to fetch'))
    expect(notice.value).toBe('連線失敗，請稍後再試')
    expect(errorMessage(new Error('NetworkError when attempting to fetch resource.'))).toBe('連線失敗，請稍後再試')
  })
})
