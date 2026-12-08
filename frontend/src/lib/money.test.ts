import { describe, expect, it } from 'vitest'
import { formatCurrencyAmount, formatMoney, formatPercent, formatPrice, isZeroMoney, mulDecimals, negateMoney, signedMoney, sumMoney } from './money'

describe('formatMoney', () => {
  it('四捨五入到整數並加千分位，不帶前綴', () => {
    expect(formatMoney('1234.5')).toBe('1,235')
    expect(formatMoney('-1234.5')).toBe('−1,235')
    expect(formatMoney('999.5')).toBe('1,000')
    expect(formatMoney('12345678.4')).toBe('12,345,678')
  })
  it('零或四捨五入為零不帶正負號', () => {
    expect(formatMoney('0.4')).toBe('0')
    expect(formatMoney('-0.4')).toBe('0')
    expect(formatMoney('-0.00')).toBe('0')
    expect(formatMoney('0', { sign: true })).toBe('0')
  })
  it('支援 USD', () => {
    expect(formatMoney('12.5', { currency: 'USD' })).toBe('US$12.50')
    expect(formatMoney('500', { currency: 'USD' })).toBe('US$500')
    expect(formatMoney('1234.567', { currency: 'USD' })).toBe('US$1,234.57')
    expect(formatMoney('-0.005', { currency: 'USD' })).toBe('−US$0.01')
    expect(formatMoney('12.5')).toBe('13')
    expect(formatMoney('5000', { currency: 'USD' })).toBe('US$5,000')
  })
  it('sign 選項為正數加 +', () => {
    expect(formatMoney('5', { sign: true })).toBe('+5')
    expect(formatMoney('-180', { sign: true })).toBe('−180')
  })
  it('超過浮點數精度的金額不失真', () => {
    expect(formatMoney('12345678901234567.89')).toBe('12,345,678,901,234,568')
  })
})

describe('formatPrice', () => {
  it('保留最多 4 位小數並去尾端 0', () => {
    expect(formatPrice('156.7100')).toBe('156.71')
    expect(formatPrice('100.0000')).toBe('100')
    expect(formatPrice('240.75', { currency: 'USD' })).toBe('US$240.75')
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

describe('sumMoney', () => {
  it('以字串精確加總，不經過浮點數', () => {
    expect(sumMoney(['306088', '78794.4024'])).toBe('384882.4024')
    expect(sumMoney(['0.1', '0.2'])).toBe('0.3')
    expect(sumMoney(['-5', '2.5'])).toBe('-2.5')
    expect(sumMoney([])).toBe('0')
    expect(sumMoney(['9015027.5806903233', '1'])).toBe('9015028.5806903233')
  })
})

describe('negateMoney', () => {
  it('negateMoney', () => {
    expect(negateMoney('2500')).toBe('-2500')
    expect(negateMoney('-300')).toBe('300')
    expect(negateMoney('0')).toBe('0')
    expect(negateMoney('-0.00')).toBe('0')
    expect(negateMoney('1.50')).toBe('-1.5')
  })
})

describe('signedMoney', () => {
  const fmt = (s: string) => formatMoney(s)
  it('正數補 +，負數與 0 不補', () => {
    expect(signedMoney('50', fmt)).toBe('+50')
    expect(signedMoney('-2500', fmt)).toBe('−2,500')
    expect(signedMoney('0', fmt)).toBe('0')
  })
})

describe('formatCurrencyAmount', () => {
  it('幣別代號加金額，依幣別小數位：台幣整數、美元固定兩位', () => {
    expect(formatCurrencyAmount('12340', 'TWD')).toBe('TWD 12,340')
    expect(formatCurrencyAmount('12339.5', 'TWD')).toBe('TWD 12,340')
    expect(formatCurrencyAmount('25', 'USD')).toBe('USD 25.00')
    expect(formatCurrencyAmount('1234.567', 'USD')).toBe('USD 1,234.57')
    expect(formatCurrencyAmount('-0.5', 'USD')).toBe('USD −0.50')
    expect(formatCurrencyAmount('-0.004', 'USD')).toBe('USD 0.00')
  })
  it('未列出的幣別以兩位小數顯示', () => {
    expect(formatCurrencyAmount('7.1', 'EUR')).toBe('EUR 7.10')
  })
})

describe('mulDecimals', () => {
  it('精確相乘並保留小數位', () => {
    expect(mulDecimals('10', '600')).toBe('6000')
    expect(mulDecimals('2.5', '10.5')).toBe('26.25')
    expect(mulDecimals('-2', '0.5')).toBe('-1.0')
  })
  it('格式不符回傳 null', () => {
    expect(mulDecimals('abc', '1')).toBeNull()
    expect(mulDecimals('1e3', '1')).toBeNull()
    expect(mulDecimals('', '1')).toBeNull()
  })
})
