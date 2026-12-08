import { categoryLabel, tagName } from '../catalog'
import { rowDescription, rowDiff } from '../batchEdit'
import { formatDate } from '../dates'
import type { BatchChanges, BatchRow } from '../events'
import { formatMoney } from '../money'
import { nameText } from './format'
import type { DiffLine, ItemCtx, ItemDef } from './types'

// ---- 批次修改列 ----

// 一列加上整批的變更：草稿時勾選的列依變更預先算出差異，已確認時用修改紀錄的前後內容
export interface BatchItem {
  row: BatchRow
  changes: BatchChanges
}

// 套用變更後的分類與標籤：標籤先移除再加上
function applied(r: BatchRow, c: BatchChanges): Record<string, unknown> {
  const remove = new Set(c.remove_tag_ids ?? [])
  const tags = r.tag_ids.filter((t) => !remove.has(t))
  for (const t of c.add_tag_ids ?? []) if (!tags.includes(t)) tags.push(t)
  return { category_id: c.category_id || r.category_id, tag_ids: tags }
}

// rowDiff 的「標籤：原 → 新」文字拆回差異行；用語統一為「分類」
function toDiff(text: string): DiffLine {
  const colon = text.indexOf('：')
  const label = text.slice(0, colon)
  const [from, to] = text.slice(colon + 1).split(' → ')
  return { label: label === '消費類型' ? '分類' : label, from, to }
}

function batchDiffs({ row: r, changes }: BatchItem, ctx: ItemCtx): DiffLine[] {
  if (!r.selected) return []
  const confirmed = ctx.status !== 'draft'
  if (!confirmed && !r.applicable) return []
  const pair = confirmed
    ? { before: r.before, after: r.after }
    : { before: { category_id: r.category_id, tag_ids: r.tag_ids }, after: applied(r, changes) }
  const category = (id: string) => nameText(ctx.expenseCats, () => categoryLabel(ctx.expenseCats, id))
  const tag = (id: string) => nameText(ctx.tagCats, () => tagName(ctx.tagCats, id))
  return rowDiff(pair, category, tag).map(toDiff)
}

export const batchRowDef: ItemDef<BatchItem> = {
  kind: 'batch_row',
  label: '批次修改',
  amountKey: 'amount',
  row(item, ctx) {
    const r = item.row
    const draft = ctx.status === 'draft'
    const blocked = draft && !r.applicable
    return {
      label: '批次修改',
      main: `${formatDate(r.occurred_on)} ${rowDescription(r)}`.trim(),
      amount: r.amount ? { text: formatMoney(r.amount, { currency: r.currency === 'USD' ? 'USD' : 'TWD' }) } : undefined,
      meta: blocked && r.reason ? [{ text: r.reason }] : [],
      diffs: batchDiffs(item, ctx),
      checked: r.selected,
      disabled: blocked,
    }
  },
  fields: [],
}

// ---- 帳戶差異（快照修正） ----

export interface AccountDiff {
  label: string
  account_id: string | null
  before: string | null
  after: string | null
  change: string
}

const orDash = (v: string | null): string => (v === null ? '—' : formatMoney(v))

export const accountDiffDef: ItemDef<AccountDiff> = {
  kind: 'account_diff',
  label: '帳戶差異',
  row: (d) => ({
    label: '帳戶差異',
    main: d.label,
    amount: { text: formatMoney(d.change, { sign: true }) },
    meta: [{ text: `${orDash(d.before)} → ${orDash(d.after)}` }],
    diffs: [],
  }),
  fields: [],
}

export const MISC_DEFS = {
  batch_row: batchRowDef,
  account_diff: accountDiffDef,
}
