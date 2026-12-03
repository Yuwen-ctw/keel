// 修改提案（amendment）的欄位白名單、鎖定欄位與比較規則；白名單與後端 amendTargets 相同
export type AmendTarget =
  | 'expense_line'
  | 'income_line'
  | 'budget_entry'
  | 'transfer'
  | 'balance_snapshot'
  | 'investment_trade'

export interface Amendment {
  target: string
  target_id: string
  action: 'update' | 'void' | string
  set?: Record<string, unknown>
  current?: Record<string, unknown>
  // 已確認時才有：修改紀錄中的修改前內容
  before?: Record<string, unknown>
}

export const AMEND_FIELDS: Record<AmendTarget, string[]> = {
  expense_line: ['amount', 'currency', 'merchant', 'item', 'note', 'category_id', 'tag_ids', 'budget_override_id'],
  income_line: ['amount', 'currency', 'category_id', 'account_id', 'note', 'basket_account_id'],
  budget_entry: ['amount', 'budget_id', 'note'],
  transfer: ['amount_from', 'amount_to', 'fx_rate', 'note'],
  balance_snapshot: ['amount'],
  investment_trade: ['quantity', 'price', 'fee', 'tax', 'note'],
}

// 表單上顯示但不可修改的欄位
export const AMEND_LOCKED: Record<AmendTarget, string[]> = {
  expense_line: [],
  income_line: [],
  budget_entry: ['kind'],
  transfer: ['from_account_id', 'to_account_id'],
  balance_snapshot: ['account_id', 'delta'],
  investment_trade: ['account_id', 'symbol'],
}

const NUMERIC_FIELDS = new Set(['amount', 'amount_from', 'amount_to', 'quantity', 'price', 'fee', 'tax', 'fx_rate'])
const ID_FIELDS = new Set(['category_id', 'account_id', 'budget_override_id', 'basket_account_id', 'budget_id'])

// 可為 null 的 ID 欄位與 fx_rate：空字串視為 null；文字欄位：沒有值視為空字串
const norm = (k: string, v: unknown) =>
  ID_FIELDS.has(k) || k === 'fx_rate' ? (v === '' || v == null ? null : v) : (v ?? '')
const isBlank = (v: unknown) => v == null || (typeof v === 'string' && v.trim() === '')
const sortedKey = (ids: unknown) => JSON.stringify([...((ids as string[] | undefined) ?? [])].sort())

// 只放有變更的欄位：金額以數值比較（120 與 120.00 相同），標籤以集合比較
export function changedFields(next: Record<string, unknown>, base: Record<string, unknown>, keys: string[]): Record<string, unknown> {
  const set: Record<string, unknown> = {}
  for (const k of keys) {
    const a = next[k]
    const b = base[k]
    let same: boolean
    if (k === 'tag_ids') same = sortedKey(a) === sortedKey(b)
    else if (NUMERIC_FIELDS.has(k)) {
      // 空白（null、undefined、空字串）只與空白相同；兩邊都有值才以數值比較，無法解析（NaN）視為有變更
      const ba = isBlank(a)
      const bb = isBlank(b)
      same = ba || bb ? ba && bb : Number(a) === Number(b)
    } else same = norm(k, a) === norm(k, b)
    if (!same) set[k] = k === 'tag_ids' ? a : norm(k, a)
  }
  return set
}

export function amendFormLine(_target: AmendTarget, current: Record<string, unknown>, set: Record<string, unknown>): Record<string, unknown> {
  return { ...current, ...set }
}

// 表單送出值對目前值的差異；不在表單上的白名單欄位不會出現
export function amendSet(target: AmendTarget, submitted: Record<string, unknown>, current: Record<string, unknown>): Record<string, unknown> {
  return changedFields(submitted, current, AMEND_FIELDS[target].filter((k) => k in submitted))
}
