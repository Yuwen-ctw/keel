import { describe, expect, it } from 'vitest'
import { DIET_RANGES, rangeFor } from './dietRanges'

describe('rangeFor', () => {
  it('2w 含今天共 14 天，以日為單位', () => {
    expect(rangeFor('2w', '2026-11-26')).toEqual({ from: '2026-11-13', to: '2026-11-26', period: 'day' })
  })
  it('3d、1w、1m 的起日', () => {
    expect(rangeFor('3d', '2026-11-26').from).toBe('2026-11-24')
    expect(rangeFor('1w', '2026-11-26').from).toBe('2026-11-20')
    expect(rangeFor('1m', '2026-11-26')).toMatchObject({ from: '2026-10-28', period: 'day' })
  })
  it('3m 以週、6m 與 1y 以月', () => {
    expect(rangeFor('3m', '2026-11-26')).toEqual({ from: '2026-08-27', to: '2026-11-26', period: 'week' })
    expect(rangeFor('6m', '2026-11-26')).toMatchObject({ from: '2026-05-27', period: 'month' })
    expect(rangeFor('1y', '2026-11-26')).toEqual({ from: '2025-11-27', to: '2026-11-26', period: 'month' })
  })
  it('標籤', () => {
    expect(DIET_RANGES.map((r) => r.label)).toEqual(['3天', '1週', '2週', '1月', '3月', '半年', '1年'])
  })
})
