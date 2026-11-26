import { beforeEach, describe, expect, it, vi } from 'vitest'

const api = vi.fn()
vi.mock('./api', () => ({ api: (...a: unknown[]) => api(...a) }))

import { currentVersion, fetchLatestVersion, formatVersion } from './version'

describe('formatVersion', () => {
  it('日期與 commit：2026.11.28（7b1ef63）', () => {
    expect(formatVersion('7b1ef63', '2026-11-28')).toBe('2026.11.28（7b1ef63）')
  })

  it('兩者皆空：開發版', () => {
    expect(formatVersion('', '')).toBe('開發版')
  })

  it('只有 commit：只顯示 commit', () => {
    expect(formatVersion('7b1ef63-dirty', '')).toBe('7b1ef63-dirty')
  })
})

describe('currentVersion', () => {
  it('測試環境沒有建置參數：開發版', () => {
    expect(currentVersion()).toBe('開發版')
  })
})

describe('fetchLatestVersion', () => {
  // 不可寫成 () => api.mockReset()：beforeEach 回傳的函式會被當成清理函式在測試後呼叫
  beforeEach(() => {
    api.mockReset()
  })

  it('呼叫版本 API 並格式化', async () => {
    api.mockResolvedValue({ commit: 'abc1234', built_at: '2026-11-30' })
    await expect(fetchLatestVersion()).resolves.toBe('2026.11.30（abc1234）')
    expect(api).toHaveBeenCalledWith('GET', '/v1/version')
  })

  it('API 失敗：無法取得', async () => {
    api.mockImplementation(async () => {
      throw new Error('network')
    })
    expect(await fetchLatestVersion()).toBe('無法取得')
  })
})
