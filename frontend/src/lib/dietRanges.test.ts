import { describe, expect, it } from 'vitest'
import { DIET_RANGES, rangeFor } from './dietRanges'

describe('rangeFor', () => {
  it('1w 含今天共 7 天，以日為單位', () => {
    expect(rangeFor('1w', '2026-11-26')).toEqual({ from: '2026-11-20', to: '2026-11-26', period: 'day' })
  })
  it('1m 以日', () => {
    expect(rangeFor('1m', '2026-11-26')).toMatchObject({ from: '2026-10-28', period: 'day' })
  })
  it('3m 以週、6m 與 1y 以月', () => {
    expect(rangeFor('3m', '2026-11-26')).toEqual({ from: '2026-08-27', to: '2026-11-26', period: 'week' })
    expect(rangeFor('6m', '2026-11-26')).toMatchObject({ from: '2026-05-27', period: 'month' })
    expect(rangeFor('1y', '2026-11-26')).toEqual({ from: '2025-11-27', to: '2026-11-26', period: 'month' })
  })
  it('標籤一律中文', () => {
    expect(DIET_RANGES.map((r) => r.label)).toEqual(['一週', '一個月', '三個月', '半年', '一年'])
  })
})
