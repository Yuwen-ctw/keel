import { describe, expect, it } from 'vitest'
import { fromTaipeiLocal, timeTaipei, toTaipeiLocal } from './dates'

describe('台北時間轉換', () => {
  it('00:00 與 23:59', () => {
    expect(toTaipeiLocal('2026-11-26T00:00:00+08:00')).toBe('2026-11-26T00:00')
    expect(timeTaipei('2026-11-26T00:00:00+08:00')).toBe('00:00')
    expect(toTaipeiLocal('2026-11-26T23:59:00+08:00')).toBe('2026-11-26T23:59')
    expect(timeTaipei('2026-11-26T23:59:00+08:00')).toBe('23:59')
  })
  it('其他時區的時間換算成台北，可跨日', () => {
    expect(toTaipeiLocal('2026-11-26T20:30:00Z')).toBe('2026-11-27T04:30')
    expect(timeTaipei('2026-11-26T16:00:00-05:00')).toBe('05:00')
  })
  it('不受系統時區影響', () => {
    const env = (globalThis as unknown as { process: { env: Record<string, string | undefined> } }).process.env
    const old = env.TZ
    env.TZ = 'America/Los_Angeles'
    try {
      expect(toTaipeiLocal('2026-11-26T12:30:00+08:00')).toBe('2026-11-26T12:30')
    } finally {
      if (old === undefined) delete env.TZ
      else env.TZ = old
    }
  })
  it('fromTaipeiLocal 加上 +08:00 並可往返', () => {
    expect(fromTaipeiLocal('2026-11-26T00:00')).toBe('2026-11-26T00:00:00+08:00')
    expect(toTaipeiLocal(fromTaipeiLocal('2026-11-26T23:59'))).toBe('2026-11-26T23:59')
  })
})
