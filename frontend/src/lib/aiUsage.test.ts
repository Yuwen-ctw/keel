import { beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.fn()
vi.mock('./api', () => ({ api: (...a: unknown[]) => api(...a) }))

import { fetchTodayUsage, formatTodayUsage, formatTokensK } from './aiUsage'

describe('formatTokensK', () => {
  it('以 k 為單位、小數一位四捨五入', () => {
    expect(formatTokensK(123456)).toBe('123.5k')
    expect(formatTokensK(0)).toBe('0.0k')
    expect(formatTokensK(49)).toBe('0.0k')
    expect(formatTokensK(50)).toBe('0.1k')
    expect(formatTokensK(500000)).toBe('500.0k')
    expect(formatTokensK(999950)).toBe('1000.0k')
  })
})

describe('formatTodayUsage', () => {
  it('已用 / 上限', () => {
    expect(formatTodayUsage({ used: 123456, limit: 500000 })).toBe('123.5k / 500.0k')
  })

  it('超過上限時照實顯示', () => {
    expect(formatTodayUsage({ used: 512300, limit: 500000 })).toBe('512.3k / 500.0k')
  })

  it('上限為 0（不限制）時只顯示已用量', () => {
    expect(formatTodayUsage({ used: 123456, limit: 0 })).toBe('123.5k')
  })
})

describe('fetchTodayUsage', () => {
  beforeEach(() => {
    api.mockReset()
  })

  it('讀取今日用量並格式化', async () => {
    api.mockResolvedValueOnce({ used: 123456, limit: 500000 })
    await expect(fetchTodayUsage()).resolves.toBe('123.5k / 500.0k')
    expect(api).toHaveBeenCalledWith('GET', '/v1/ai/usage/today')
  })

  it('讀取失敗時顯示無法讀取', async () => {
    api.mockRejectedValueOnce(new Error('boom'))
    await expect(fetchTodayUsage()).resolves.toBe('無法讀取')
  })
})
