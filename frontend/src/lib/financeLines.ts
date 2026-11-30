import type { ExpenseLine } from '../components/ExpenseForm.vue'
import type { Currency } from './money'

export type LineKind = 'expenses' | 'incomes' | 'budget_entries' | 'transfers' | 'balances' | 'trades'

// 可編輯明細的固定順序
export const LINE_KINDS: LineKind[] = ['expenses', 'incomes', 'budget_entries', 'transfers', 'balances', 'trades']

export interface IncomeLine {
  amount: string
  currency?: Currency
  category_id: string
  account_id: string | null
  note: string
  [k: string]: unknown
}

export interface BalanceLine {
  account_id: string
  amount: string
  [k: string]: unknown
}

export interface BudgetEntryLine {
  budget_id: string
  amount: string
  kind: 'allocation' | 'withdrawal' | 'move' | string
  note: string
  currency?: Currency
  [k: string]: unknown
}

export interface TransferLine {
  from_account_id: string
  to_account_id: string
  amount_from: string
  amount_to: string
  fx_rate: string | null
  note: string
  [k: string]: unknown
}

export interface TradeLine {
  account_id: string
  symbol?: string
  name?: string
  asset_class?: string
  new_instrument?: boolean
  quantity: string
  price: string
  fee: string
  tax: string
  note: string
  [k: string]: unknown
}

export interface Finance {
  expenses?: ExpenseLine[]
  incomes?: IncomeLine[]
  budget_entries?: BudgetEntryLine[]
  transfers?: TransferLine[]
  balances?: BalanceLine[]
  trades?: TradeLine[]
  amendments?: unknown[]
}

export interface LineRef {
  kind: LineKind
  index: number
}

// 依 LINE_KINDS 順序列出所有可編輯明細
export function editableLines(f: Finance): LineRef[] {
  const out: LineRef[] = []
  for (const kind of LINE_KINDS) {
    const arr = f[kind] as unknown[] | undefined
    for (let index = 0; index < (arr?.length ?? 0); index++) out.push({ kind, index })
  }
  return out
}

// 有餘額或修正項目的草稿，不能轉成範本
export function hasFixedLines(f: Finance): boolean {
  return (f.balances?.length ?? 0) > 0 || (f.amendments?.length ?? 0) > 0
}

export function canSaveAsTemplate(ev: {
  kind: string
  status: string
  payload?: Record<string, unknown>
}): boolean {
  if (ev.status !== 'draft') return false
  if (ev.kind !== 'general' && ev.kind !== 'salary') return false
  const payload = ev.payload
  if (!payload) return false
  const keys = Object.keys(payload)
  if (keys.length !== 1 || keys[0] !== 'finance') return false
  const finance = payload.finance as Finance | null | undefined
  if (!finance || typeof finance !== 'object') return false
  if (hasFixedLines(finance)) return false
  return editableLines(finance).length >= 1
}

// 與後端 recurring.NextOn 相同：from 所在月 1 日加 everyMonths 個月，日取 min(anchorDay, 該月天數)，UTC 計算
export function nextPeriod(anchorDay: number, everyMonths: number, from: string): string {
  const [y, m] = from.split('-').map(Number)
  const first = new Date(Date.UTC(y, m - 1 + everyMonths, 1))
  const year = first.getUTCFullYear()
  const month = first.getUTCMonth()
  const daysInMonth = new Date(Date.UTC(year, month + 1, 0)).getUTCDate()
  const day = Math.min(anchorDay, daysInMonth)
  return `${year}-${String(month + 1).padStart(2, '0')}-${String(day).padStart(2, '0')}`
}

const NAME_MAX = 50

// 範本預設名稱：備註優先，否則第一筆明細的標籤；最多 50 個字元
export function defaultTemplateName(
  note: string,
  f: Finance,
  labels: (ref: LineRef) => string,
): string {
  let name = note.trim()
  if (!name) {
    const first = editableLines(f)[0]
    name = first ? labels(first).trim() : ''
  }
  return Array.from(name).slice(0, NAME_MAX).join('')
}

export function isLocked(locked: string[] | undefined, name: string): boolean {
  return locked?.includes(name) ?? false
}

// 鎖定欄位送出時維持原明細的值，不受表單整理後的結果影響
export function applyLocked<T extends object>(out: T, line: object, locked?: string[]): T {
  const result = { ...out } as Record<string, unknown>
  const src = line as Record<string, unknown>
  for (const k of locked ?? []) {
    if (k in src) result[k] = src[k]
    else delete result[k]
  }
  return result as T
}
