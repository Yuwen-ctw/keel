import type { BalanceLine } from '../financeLines'
import { negateMoney } from '../money'
import { baseDef } from './defs'
import { templateDeduction, type SheetEntry } from './events'
import { isDirty, type SheetState } from './sheet'
import type { ItemCtx } from './types'

// 週期性範本的扣款（純函式，搭配 templateAdapter）：條件成立時扣款餘額不列為項目，
// 它的修改（換帳戶、不扣款）算在支出那一項

const NUMBER = /^[+-]?\d+(\.\d+)?$/
const dirty = (e: SheetEntry, ctx: ItemCtx) => isDirty(e, baseDef(e.kind), ctx)

// 不列在項目列的扣款餘額 id
export function hiddenDeduction(s: SheetState): number | null {
  return templateDeduction(s.entries)?.balance?.id ?? null
}

// 扣款帳戶欄位的值
export function deductAccount(s: SheetState): string | null {
  const b = templateDeduction(s.entries)?.balance
  return b ? (b.value as BalanceLine).account_id || null : null
}

// 選扣款帳戶：已有扣款餘額時換帳戶；沒有時恢復先前移除的原扣款餘額，或新增一筆（delta 送出時依支出金額產生）。
// 選「不扣款」：新增的扣款餘額直接刪除，原有的標為移除。扣款帳戶欄位的錯誤一併清除
export function setDeductAccount(s: SheetState, accountId: string | null): SheetState {
  const d = templateDeduction(s.entries)
  if (!d) return s
  const b = d.balance
  let entries = s.entries
  let nextId = s.nextId
  if (accountId) {
    const removed = b ? undefined : s.entries.find((e) => e.kind === 'balance' && e.removed && e.source)
    const target = b ?? removed
    if (target) {
      entries = s.entries.map((e) =>
        e.id === target.id ? { ...e, removed: false, value: { ...(e.value as BalanceLine), account_id: accountId } } : e,
      )
    } else {
      const added: SheetEntry = {
        id: nextId++,
        kind: 'balance',
        value: { account_id: accountId, amount: '', delta: '' },
        initial: null,
        removed: false,
        source: null,
      }
      entries = [...s.entries, added]
    }
  } else if (b) {
    entries = b.source ? s.entries.map((e) => (e.id === b.id ? { ...e, removed: true } : e)) : s.entries.filter((e) => e.id !== b.id)
  }
  const errors = new Map(s.errors)
  const own = errors.get(d.expense.id)
  if (own && 'deduct_account' in own) {
    const { deduct_account: _drop, ...rest } = own
    if (Object.keys(rest).length) errors.set(d.expense.id, rest)
    else errors.delete(d.expense.id)
  }
  return { ...s, entries, nextId, errors }
}

// 項目變動後的調整（prev → next）：
// - 條件由成立變為不成立：扣款餘額成為一般的餘額項目，增減依目前支出金額更新
// - 條件成立且目前項目是扣款餘額（例如移除其他項目後切到它）：改為支出
export function settleDeduction(prev: SheetState, next: SheetState): SheetState {
  const before = templateDeduction(prev.entries)
  const after = templateDeduction(next.entries)
  let s = next
  if (before?.balance && !after) {
    const id = before.balance.id
    const expense = s.entries.find((e) => e.id === before.expense.id)
    const amount = String(expense?.value?.amount ?? '').trim()
    const bal = s.entries.find((e) => e.id === id)
    if (bal && !bal.removed && NUMBER.test(amount)) {
      const delta = negateMoney(amount)
      if ((bal.value as BalanceLine).delta !== delta)
        s = { ...s, entries: s.entries.map((e) => (e.id === id ? { ...e, value: { ...(e.value as BalanceLine), delta } } : e)) }
    }
  }
  if (after?.balance && s.current === after.balance.id) s = { ...s, current: after.expense.id }
  return s
}

// 條件成立時扣款餘額（含已移除的）是否有修改
export function deductionDirty(s: SheetState, ctx: ItemCtx): boolean {
  if (!templateDeduction(s.entries)) return false
  return s.entries.some((e) => e.kind === 'balance' && dirty(e, ctx))
}

// 「儲存 n 項變更」的 n：條件成立時扣款餘額的修改併入支出，支出也有修改時只算一項
export function templateDirtyCount(s: SheetState, ctx: ItemCtx): number {
  const d = templateDeduction(s.entries)
  if (!d) return s.entries.filter((e) => dirty(e, ctx)).length
  const others = s.entries.filter((e) => e.kind !== 'balance' && dirty(e, ctx)).length
  return others + (deductionDirty(s, ctx) && !dirty(d.expense, ctx) ? 1 : 0)
}
