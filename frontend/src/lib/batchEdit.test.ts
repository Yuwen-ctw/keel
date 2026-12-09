import { describe, expect, it } from 'vitest'
import { batchTitle, rowChanges, rowDescription, selectedTotals, setAll, toggle } from './batchEdit'
import type { BatchRow, BatchView } from './events'

const row = (id: string, over: Partial<BatchRow> = {}): BatchRow => ({
  line_id: id,
  selected: true,
  occurred_on: '2026-12-03',
  merchant: '',
  item: '',
  note: '',
  amount: '100',
  currency: 'TWD',
  category_id: 'c-life',
  tag_ids: [],
  applicable: true,
  ...over,
})

const view = (rows: BatchRow[]): BatchView => ({
  target: 'expense_line',
  changes: { category_id: 'c-eat', add_tag_ids: ['t-out'] },
  rows,
})

const names = (id: string) => ({ 'c-eat': '生活／吃', 'c-life': '生活', 't-out': '外食', 't-late': '宵夜' })[id] ?? id
// 差異的文字形式，方便比對
const diffText = (r: Parameters<typeof rowChanges>[0]) => rowChanges(r, names, names).map((d) => `${d.label}：${d.from} → ${d.to}`)

describe('batchEdit', () => {
  it('selectedTotals 只加總勾選的列，依幣別分列、台幣在前', () => {
    const rows = [
      row('a', { amount: '12000', currency: 'TWD' }),
      row('b', { amount: '20.5', currency: 'USD' }),
      row('c', { amount: '340', currency: 'TWD' }),
      row('d', { amount: '4.5', currency: 'USD' }),
      row('e', { amount: '999', currency: 'TWD', selected: false }),
    ]
    expect(selectedTotals(rows)).toEqual([
      { currency: 'TWD', amount: '12340' },
      { currency: 'USD', amount: '25' },
    ])
    expect(selectedTotals([row('a', { selected: false })])).toEqual([])
  })


  it('toggle 只切換指定的列，送回 target、changes、candidates', () => {
    const v = view([row('a'), row('b', { selected: false }), row('x', { applicable: false, selected: false, reason: '已作廢' })])
    expect(toggle(v, 'b')).toEqual({
      target: 'expense_line',
      changes: { category_id: 'c-eat', add_tag_ids: ['t-out'] },
      candidates: [
        { line_id: 'a', selected: true },
        { line_id: 'b', selected: true },
        { line_id: 'x', selected: false },
      ],
    })
    expect(toggle(v, 'a').candidates[0].selected).toBe(false)
    // 不能套用的列不可勾選
    expect(toggle(v, 'x').candidates[2].selected).toBe(false)
  })

  it('setAll 只影響可套用的列', () => {
    const v = view([row('a', { selected: false }), row('b'), row('x', { applicable: false, selected: false, reason: '已作廢' })])
    expect(setAll(v, true).candidates).toEqual([
      { line_id: 'a', selected: true },
      { line_id: 'b', selected: true },
      { line_id: 'x', selected: false },
    ])
    expect(setAll(v, false).candidates.map((c) => c.selected)).toEqual([false, false, false])
  })

  it('batchTitle：總筆數與已選筆數，千分位', () => {
    const rows = Array.from({ length: 87 }, (_, i) => row(String(i), { selected: i < 82 }))
    expect(batchTitle(rows)).toBe('批次修改 · 87 筆（已選 82）')
    expect(batchTitle(Array.from({ length: 1000 }, (_, i) => row(String(i))))).toBe('批次修改 · 1,000 筆（已選 1,000）')
  })

  it('rowDescription：商家／品項，都沒有時用備註', () => {
    expect(rowDescription(row('a', { merchant: '全家', item: '便當' }))).toBe('全家 · 便當')
    expect(rowDescription(row('a', { item: '便當' }))).toBe('便當')
    expect(rowDescription(row('a', { note: '午餐' }))).toBe('午餐')
  })

  it('rowChanges 列出消費類型與標籤的原本 → 改為；沒有變化時為空', () => {
    const r = row('a', {
      before: { category_id: 'c-life', tag_ids: ['t-late'], amount: '100' },
      after: { category_id: 'c-eat', tag_ids: ['t-out'], amount: '100' },
    })
    expect(diffText(r)).toEqual(['分類：生活 → 生活／吃', '標籤：宵夜 → 外食'])
    const same = row('b', { before: { category_id: 'c-eat', tag_ids: [] }, after: { category_id: 'c-eat', tag_ids: [] } })
    expect(diffText(same)).toEqual([])
    expect(diffText(row('c', { before: { tag_ids: [] }, after: { tag_ids: ['t-out'] } }))).toEqual(['標籤：— → 外食'])
  })
})

describe('batchEdit 修正', () => {
  it('rowChanges 以集合比較標籤：順序不同但內容相同時不算變更', () => {
    const r = row('a', { before: { category_id: 'c-eat', tag_ids: ['t-out', 't-late'] }, after: { category_id: 'c-eat', tag_ids: ['t-late', 't-out'] } })
    expect(diffText(r)).toEqual([])
  })
})

describe('rowChanges', () => {
  it('回傳結構化差異，名稱含 → 時不影響拆分', () => {
    const r = { before: { category_id: 'a', tag_ids: [] }, after: { category_id: 'b', tag_ids: ['t'] } }
    const names = (id: string) => ({ a: '甲 → 乙', b: '丙', t: '標' })[id] ?? id
    expect(rowChanges(r, names, names)).toEqual([
      { label: '分類', from: '甲 → 乙', to: '丙' },
      { label: '標籤', from: '—', to: '標' },
    ])
  })
})
