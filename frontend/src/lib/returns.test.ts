import { describe, expect, it } from 'vitest'
import { formatQuantity, signClass, signedAmount, signedRate } from './returns'

describe('returns', () => {
  it('signedRate：正數加 +、負數照 formatPercent、null 為「—」', () => {
    expect(signedRate('0.425')).toBe('+42.5%')
    expect(signedRate('-0.042')).toBe('−4.2%')
    expect(signedRate('0')).toBe('0%')
    expect(signedRate(null)).toBe('—')
  })

  it('signClass：null 與 0 為空字串，正負各自對應', () => {
    expect(signClass(null)).toBe('')
    expect(signClass('0')).toBe('')
    expect(signClass('0.0000')).toBe('')
    expect(signClass('-1')).toBe('neg')
    expect(signClass('0.01')).toBe('pos')
  })

  it('signedAmount：正數帶 +、負數帶負號、null 為「—」', () => {
    expect(signedAmount('328700', 'TWD')).toBe('+328,700')
    expect(signedAmount('-1200', 'TWD')).toBe('−1,200')
    expect(signedAmount('12.5', 'USD')).toBe('+US$12.50')
    expect(signedAmount(null, 'TWD')).toBe('—')
  })

  it('formatQuantity：整數加千分位、小數去尾端 0', () => {
    expect(formatQuantity('6000.0000')).toBe('6,000')
    expect(formatQuantity('12.5000')).toBe('12.5')
    expect(formatQuantity('-3')).toBe('−3')
  })
})
