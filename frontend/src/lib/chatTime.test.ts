import { describe, expect, it } from 'vitest'
import { dayLabel, infoTimeLabel, taipeiDay, timeLabel } from './chatTime'

describe('chatTime', () => {
  it('以台北時區判斷日期', () => {
    expect(taipeiDay('2026-11-24T16:30:00Z')).toBe('2026-11-25') // UTC 前一天，台北已是隔天
    expect(taipeiDay('2026-11-24T15:59:00Z')).toBe('2026-11-24')
  })

  it('日期標籤：今天、昨天、本年、往年', () => {
    expect(dayLabel('2026-11-25T01:00:00Z', '2026-11-25')).toBe('今天')
    expect(dayLabel('2026-11-24T01:00:00Z', '2026-11-25')).toBe('昨天')
    expect(dayLabel('2026-11-23T01:00:00Z', '2026-11-25')).toBe('11/23（一）')
    expect(dayLabel('2025-12-31T01:00:00Z', '2026-11-25')).toBe('2025/12/31（三）')
    expect(dayLabel('2025-12-31T01:00:00Z', '2026-01-01')).toBe('昨天') // 跨年的昨天
    expect(dayLabel('2026-02-28T01:00:00Z', '2026-03-01')).toBe('昨天') // 跨月
  })

  it('時間：24 小時制 HH:mm', () => {
    expect(timeLabel('2026-11-24T16:05:00Z')).toBe('00:05')
    expect(timeLabel('2026-11-25T05:30:00Z')).toBe('13:30')
  })

  it('資訊卡建立時間：本年省略年份，往年與跨年顯示年份', () => {
    expect(infoTimeLabel('2026-11-26T01:12:00Z', '2026-11-26')).toBe('11/26 09:12')
    expect(infoTimeLabel('2025-11-26T01:12:00Z', '2026-11-26')).toBe('2025/11/26 09:12')
    expect(infoTimeLabel('2026-12-31T16:30:00Z', '2026-12-31')).toBe('2027/01/01 00:30')
  })
})
