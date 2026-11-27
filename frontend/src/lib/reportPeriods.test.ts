import { describe, expect, it } from 'vitest'
import {
  averageDays,
  calendarCells,
  heatLevel,
  monthColumns,
  monthDays,
  monthRange,
  shiftMonth,
  yearRangeOf,
} from './reportPeriods'

describe('reportPeriods', () => {
  it('monthColumns：最新在前；過去年度 12 個月、今年到本月、未來年度沒有', () => {
    const y2025 = monthColumns(2025, '2026-11-27')
    expect(y2025).toHaveLength(12)
    expect(y2025[0]).toBe('2025-12')
    expect(y2025[11]).toBe('2025-01')
    expect(monthColumns(2026, '2026-03-01')).toEqual(['2026-03', '2026-02', '2026-01'])
    expect(monthColumns(2027, '2026-11-27')).toEqual([])
  })

  it('monthDays：舊到新；本月只到今天、未來月份沒有', () => {
    expect(monthDays('2026-11', '2026-11-03')).toEqual(['2026-11-01', '2026-11-02', '2026-11-03'])
    expect(monthDays('2024-02', '2026-11-27')).toHaveLength(29)
    expect(monthDays('2026-12', '2026-11-27')).toEqual([])
  })

  it('averageDays：過去月份為當月天數，本月為到今天的天數', () => {
    expect(averageDays('2026-11', '2026-11-27')).toBe(27)
    expect(averageDays('2026-10', '2026-11-27')).toBe(31)
  })

  it('calendarCells：週日開頭，前面補空格，長度為 7 的倍數', () => {
    expect(calendarCells('2026-11')[0]).toBe('2026-11-01') // 2026-11-01 是週日
    expect(calendarCells('2026-12').slice(0, 3)).toEqual([null, null, '2026-12-01']) // 週二
    expect(calendarCells('2026-12').length % 7).toBe(0)
    expect(calendarCells('2026-12').filter((d) => d !== null)).toHaveLength(31)
  })

  it('heatLevel：非正數或沒有最大值為 0，其餘依比例分四級', () => {
    expect([heatLevel(0, 100), heatLevel(-5, 100), heatLevel(1, 100), heatLevel(50, 100), heatLevel(100, 100), heatLevel(5, 0)]).toEqual([
      0, 0, 1, 2, 4, 0,
    ])
  })

  it('shiftMonth、monthRange、yearRangeOf', () => {
    expect(shiftMonth('2026-01', -1)).toBe('2025-12')
    expect(shiftMonth('2026-12', 1)).toBe('2027-01')
    expect(monthRange('2026-02')).toEqual({ from: '2026-02-01', to: '2026-02-28' })
    expect(yearRangeOf(2026)).toEqual({ from: '2026-01-01', to: '2026-12-31' })
  })
})
