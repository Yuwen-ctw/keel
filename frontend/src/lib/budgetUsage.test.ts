import { describe, expect, it } from 'vitest'
import { budgetUsage } from './budgetUsage'

describe('budgetUsage', () => {
  it('一般情況：支出 ÷（支出 + 餘額）', () => {
    expect(budgetUsage('300', '700')).toEqual({ pct: 30, width: 30, over: false })
  })

  it('超過 100%：進度條最多滿格並標示超支', () => {
    expect(budgetUsage('1200', '-200')).toEqual({ pct: 120, width: 100, over: true })
  })

  it('分母 ≤ 0 且有支出（期初已超支）：比例為 null、滿格、超支', () => {
    expect(budgetUsage('500', '-800')).toEqual({ pct: null, width: 100, over: true })
  })

  it('支出與分母皆為 0：0%', () => {
    expect(budgetUsage('0', '0')).toEqual({ pct: 0, width: 0, over: false })
  })

  it('沒有支出：0%', () => {
    expect(budgetUsage('0', '42000')).toEqual({ pct: 0, width: 0, over: false })
  })

  it('小數金額以整數單位計算並四捨五入', () => {
    expect(budgetUsage('33.3333', '66.6667')).toEqual({ pct: 33, width: 33, over: false })
  })

  it('以整數運算四捨五入，0.5 進位（與 Math.round 相同）', () => {
    expect(budgetUsage('1', '7').pct).toBe(13)
    expect(budgetUsage('1', '1').pct).toBe(50)
    expect(budgetUsage('-1', '9')).toEqual({ pct: -12, width: 0, over: false })
  })

  it('金額格式不符或超過 4 位小數時丟出錯誤，不當成 0', () => {
    expect(() => budgetUsage('abc', '100')).toThrow()
    expect(() => budgetUsage('', '100')).toThrow()
    expect(() => budgetUsage('100', '1.23456')).toThrow()
  })
})
