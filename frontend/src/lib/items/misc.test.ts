import { describe, expect, it } from 'vitest'
import type { BatchChanges, BatchRow } from '../events'
import { itemDef } from './registry'
import { makeTestCtx } from './testCtx'

const row = (over: Partial<BatchRow> = {}): BatchRow => ({
  line_id: 'l1', selected: true, occurred_on: '2026-12-05', merchant: '八方雲集', item: '鍋貼', note: '',
  amount: '120', currency: 'TWD', category_id: 'c1', tag_ids: ['t1'], applicable: true, ...over,
})
const changes: BatchChanges = { category_id: 'c2', add_tag_ids: ['t2'], remove_tag_ids: ['t1'] }
const texts = (m: { text: string }[]) => m.map((x) => x.text)

describe('batch_row', () => {
  const def = itemDef('batch_row')
  it('batch row checked shows diffs, unchecked none, inapplicable disabled with reason', () => {
    const ctx = makeTestCtx()
    const on = def.row({ row: row(), changes }, ctx)
    expect(on.label).toBe('批次修改')
    expect(on.main).toBe('12/05 八方雲集 · 鍋貼')
    expect(on.amount?.text).toBe('120')
    expect(on.checked).toBe(true)
    expect(on.disabled).toBe(false)
    expect(on.diffs).toEqual([
      { label: '分類', from: '生活／吃', to: '交通' },
      { label: '標籤', from: '外食', to: '公司' },
    ])
    const off = def.row({ row: row({ selected: false }), changes }, ctx)
    expect(off.checked).toBe(false)
    expect(off.diffs).toEqual([])
    const bad = def.row({ row: row({ selected: false, applicable: false, reason: '已被刪除' }), changes }, ctx)
    expect(bad.disabled).toBe(true)
    expect(texts(bad.meta)).toEqual(['已被刪除'])
    expect(bad.diffs).toEqual([])
  })
  it('description falls back to note; USD amount', () => {
    const r = def.row({ row: row({ merchant: '', item: '', note: '轉帳備註', currency: 'USD', amount: '12.5' }), changes: {} }, makeTestCtx())
    expect(r.main).toBe('12/05 轉帳備註')
    expect(r.amount?.text).toBe('US$12.50')
  })
  it('unchanged values are not listed', () => {
    const r = def.row({ row: row(), changes: { category_id: 'c1' } }, makeTestCtx())
    expect(r.diffs).toEqual([])
  })
  it('confirmed rows use before/after, not disabled', () => {
    const confirmed = row({ before: { category_id: 'c1', tag_ids: ['t1'] }, after: { category_id: 'c2', tag_ids: ['t1'] }, applicable: false })
    const r = def.row({ row: confirmed, changes }, makeTestCtx({ status: 'confirmed' }))
    expect(r.diffs).toEqual([{ label: '分類', from: '生活／吃', to: '交通' }])
    expect(r.disabled).toBe(false)
    expect(r.meta).toEqual([])
  })
  it('names containing → stay in one side of the diff', () => {
    const ctx = makeTestCtx({ expenseCats: [{ id: 'c1', kind: 'expense', name: '甲 → 乙', parent_id: null, status: 'active', merged_into: null }, { id: 'c2', kind: 'expense', name: '丙', parent_id: null, status: 'active', merged_into: null }] })
    const r = def.row({ row: row(), changes: { category_id: 'c2' } }, ctx)
    expect(r.diffs).toEqual([{ label: '分類', from: '甲 → 乙', to: '丙' }])
  })
  it('catalog not loaded shows … not uuid', () => {
    const r = def.row({ row: row(), changes }, makeTestCtx({ expenseCats: null, tagCats: null }))
    expect(JSON.stringify(r)).not.toMatch(/c1|c2|t1|t2/)
  })
})

describe('account_diff', () => {
  const def = itemDef('account_diff')
  it('account_diff row signed change, meta 前 → 後', () => {
    const r = def.row({ label: '永豐', account_id: 'a1', before: '10000', after: '11000', change: '1000' }, makeTestCtx())
    expect(r.label).toBe('帳戶差異')
    expect(r.main).toBe('永豐')
    expect(r.amount?.text).toBe('+1,000')
    expect(texts(r.meta)).toEqual(['10,000 → 11,000'])
  })
  it('new and removed accounts show —', () => {
    const r = def.row({ label: '新帳戶', account_id: 'a9', before: null, after: '500', change: '500' }, makeTestCtx())
    expect(texts(r.meta)).toEqual(['— → 500'])
    const n = def.row({ label: '舊帳戶', account_id: 'a9', before: '500', after: null, change: '-500' }, makeTestCtx())
    expect(n.amount?.text).toBe('−500')
    expect(texts(n.meta)).toEqual(['500 → —'])
  })
})
