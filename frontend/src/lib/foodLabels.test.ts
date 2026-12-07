import { describe, expect, it } from 'vitest'
import { lookedUpLabel, SOURCE_LABEL } from './foodLabels'

describe('foodLabels', () => {
  it('估算顯示為「模型估算」', () => {
    expect(SOURCE_LABEL.estimate).toBe('模型估算')
  })
  it('網路來源的查詢日期以台北時區顯示（跨日）', () => {
    expect(lookedUpLabel({ source: 'web', looked_up_at: '2026-12-01T17:00:00Z' })).toBe('2026/12/02')
    expect(lookedUpLabel({ source: 'web', looked_up_at: '2026-12-01T15:59:59Z' })).toBe('2026/12/01')
  })
  it('web 顯示為「網路查詢」，已移除的舊來源沒有標籤也不顯示日期', () => {
    expect(SOURCE_LABEL.web).toBe('網路查詢')
    expect(SOURCE_LABEL.official).toBeUndefined()
    expect(SOURCE_LABEL.database).toBeUndefined()
    expect(lookedUpLabel({ source: 'official', looked_up_at: '2026-12-01T15:59:59Z' })).toBeNull()
  })
  it('非網路來源或沒有日期時不顯示', () => {
    expect(lookedUpLabel({ source: 'user', looked_up_at: '2026-12-01T17:00:00Z' })).toBeNull()
    expect(lookedUpLabel({ source: 'web', looked_up_at: null })).toBeNull()
  })
})
