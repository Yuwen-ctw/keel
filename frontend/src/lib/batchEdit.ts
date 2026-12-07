import { formatMoney, group, sumMoney } from './money'
import type { BatchChanges, BatchInput, BatchRow, BatchView } from './events'

// 批次修改卡片的計算：合計、勾選寫回的內容、標題與變更文字。

// 勾選的列依幣別分列的合計（台幣在前，其餘依代號排序），不換算、不跨幣別相加
export function selectedTotals(rows: BatchRow[]): { currency: string; amount: string }[] {
  const by = new Map<string, string[]>()
  for (const r of rows) {
    if (!r.selected) continue
    const list = by.get(r.currency) ?? []
    list.push(r.amount)
    by.set(r.currency, list)
  }
  return [...by.keys()]
    .sort((a, b) => (a === 'TWD' ? -1 : b === 'TWD' ? 1 : a.localeCompare(b)))
    .map((currency) => ({ currency, amount: sumMoney(by.get(currency)!) }))
}

// 合計文字：幣別代號加金額，台幣為整數、其他幣別到分，例如「TWD 12,340 ・ USD 25.00」
export function totalsText(totals: { currency: string; amount: string }[]): string {
  return totals
    .map(({ currency, amount }) => {
      if (currency === 'TWD') return `TWD ${formatMoney(amount)}`
      const s = formatMoney(amount, { currency: 'USD' }).replace('US$', '')
      const [int, cents = ''] = s.split('.')
      return `${currency} ${int}.${cents.padEnd(2, '0')}`
    })
    .join(' ・ ')
}

// 寫回內容：只送 target、changes 與每列的勾選（rows 是讀取時附上的顯示資料）
function toInput(v: BatchView, selected: (r: BatchRow) => boolean): BatchInput {
  return {
    target: v.target,
    changes: v.changes,
    candidates: v.rows.map((r) => ({ line_id: r.line_id, selected: selected(r) })),
  }
}

// 切換一列的勾選；不能套用的列維持不勾
export function toggle(v: BatchView, lineId: string): BatchInput {
  return toInput(v, (r) => (r.line_id === lineId ? r.applicable && !r.selected : r.selected))
}

// 全選或全不選：只改可套用的列
export function setAll(v: BatchView, on: boolean): BatchInput {
  return toInput(v, (r) => (r.applicable ? on : r.selected))
}

export function batchTitle(rows: BatchRow[]): string {
  const n = rows.filter((r) => r.selected).length
  return `批次修改 · ${group(String(rows.length))} 筆（已選 ${group(String(n))}）`
}

type NameOf = (id: string) => string

// 變更文字，依消費類型、加上標籤、移除標籤的順序，例如「消費類型 → 生活／吃 ・ 加上標籤 外食」
export function changesText(c: BatchChanges, categoryName: NameOf, tagName: NameOf): string {
  const parts: string[] = []
  if (c.category_id) parts.push(`消費類型 → ${categoryName(c.category_id)}`)
  if (c.add_tag_ids?.length) parts.push(`加上標籤 ${c.add_tag_ids.map(tagName).join('、')}`)
  if (c.remove_tag_ids?.length) parts.push(`移除標籤 ${c.remove_tag_ids.map(tagName).join('、')}`)
  return parts.join(' ・ ')
}

// 列的描述：商家 · 品項，都沒有時為備註
export function rowDescription(r: Pick<BatchRow, 'merchant' | 'item' | 'note'>): string {
  return [r.merchant, r.item].filter(Boolean).join(' · ') || r.note
}

const tagsOf = (v: unknown): string[] => (Array.isArray(v) ? v.map(String) : [])

// 已確認列的「原本 → 改為」（修改紀錄的前後內容）；沒有實際變化時為空陣列
export function rowDiff(r: Pick<BatchRow, 'before' | 'after'>, categoryName: NameOf, tagName: NameOf): string[] {
  const b = r.before ?? {}
  const a = r.after ?? {}
  const out: string[] = []
  if (b.category_id !== a.category_id) {
    const name = (v: unknown) => (v ? categoryName(String(v)) : '—')
    out.push(`消費類型：${name(b.category_id)} → ${name(a.category_id)}`)
  }
  const bt = tagsOf(b.tag_ids)
  const at = tagsOf(a.tag_ids)
  if (bt.join() !== at.join()) {
    const names = (ids: string[]) => ids.map(tagName).join('、') || '—'
    out.push(`標籤：${names(bt)} → ${names(at)}`)
  }
  return out
}
