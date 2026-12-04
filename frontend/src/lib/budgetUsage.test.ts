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
})
