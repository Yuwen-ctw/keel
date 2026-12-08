import { describe, expect, it } from 'vitest'
import { diffLines, nameText } from './format'
import { itemDef } from './registry'
import type { ItemCtx } from './types'

const ctx = {} as ItemCtx

describe('nameText', () => {
  it('catalog loading shows … and failed shows （無法讀取）, never uuid', () => {
    const text = () => 'uuid-should-not-show'
    expect(nameText(null, text)).toBe('…')
    expect(nameText('failed', text)).toBe('（無法讀取）')
    expect(nameText([], () => '生活')).toBe('生活')
  })
})

describe('diffLines', () => {
  const def = itemDef('expense')
  const base = { amount: '100', currency: 'TWD', merchant: '八方', item: '鍋貼', note: '', category_id: '', tag_ids: [] }

  it('只列文字不同的鍵，amountKey 不列', () => {
    const lines = diffLines(def, base, { ...base, amount: '120', item: '水餃' }, ['amount', 'item', 'merchant'], {
      ...ctx,
      expenseCats: [],
    } as unknown as ItemCtx)
    expect(lines).toEqual([{ label: '品項', from: '鍋貼', to: '水餃' }])
  })

  it('格式化後相同的鍵不列', () => {
    expect(diffLines(def, base, { ...base, item: '鍋貼' }, ['item'], ctx)).toEqual([])
  })
})
