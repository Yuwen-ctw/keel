import { describe, expect, it } from 'vitest'
import { formatMoney, formatPercent, isZeroMoney } from './money'

describe('formatMoney', () => {
  it('去掉尾端 0 並加千分位', () => {
    expect(formatMoney('1234.5000')).toBe('NT$1,234.5')
    expect(formatMoney('12345678.9')).toBe('NT$12,345,678.9')
  })
  it('負數用減號 − 開頭', () => {
    expect(formatMoney('-1200')).toBe('−NT$1,200')
    expect(formatMoney('-1200.5000')).toBe('−NT$1,200.5')
  })
  it('零不帶正負號', () => {
    expect(formatMoney('0')).toBe('NT$0')
    expect(formatMoney('0.000')).toBe('NT$0')
    expect(formatMoney('-0.00')).toBe('NT$0')
    expect(formatMoney('0', { sign: true })).toBe('NT$0')
  })
  it('支援 USD', () => {
    expect(formatMoney('5000', { currency: 'USD' })).toBe('US$5,000')
  })
  it('sign 選項為正數加 +', () => {
    expect(formatMoney('180', { sign: true })).toBe('+NT$180')
    expect(formatMoney('-180', { sign: true })).toBe('−NT$180')
  })
  it('超過浮點數精度的金額不失真', () => {
    expect(formatMoney('12345678901234567.89')).toBe('NT$12,345,678,901,234,567.89')
  })
})

describe('isZeroMoney', () => {
  it('各種寫法的 0 都是 0', () => {
    expect(isZeroMoney('0')).toBe(true)
    expect(isZeroMoney('0.00')).toBe(true)
    expect(isZeroMoney('-0.0')).toBe(true)
    expect(isZeroMoney('0.01')).toBe(false)
    expect(isZeroMoney('-5')).toBe(false)
  })
})

describe('formatPercent', () => {
  it('小數轉百分比字串', () => {
    expect(formatPercent('0.1692')).toBe('16.92%')
    expect(formatPercent('0.5')).toBe('50%')
    expect(formatPercent('-0.05')).toBe('−5%')
    expect(formatPercent('0')).toBe('0%')
  })
  it('null 顯示破折號', () => {
    expect(formatPercent(null)).toBe('—')
  })
})
