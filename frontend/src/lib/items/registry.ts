import type { LineKind } from '../financeLines'
import { FINANCE_DEFS } from './finance'
import type { FinanceKind, ItemDef, ItemKind } from './types'

// eslint-disable-next-line @typescript-eslint/no-explicit-any
export const ITEM_DEFS: Record<string, ItemDef<any>> = {
  ...FINANCE_DEFS,
}

export function itemDef(kind: ItemKind): ItemDef {
  const def = ITEM_DEFS[kind]
  if (!def) throw new Error(`unknown item kind: ${kind}`)
  return def
}

export const FINANCE_KIND_OF: Record<LineKind, FinanceKind> = {
  expenses: 'expense',
  incomes: 'income',
  budget_entries: 'budget_entry',
  transfers: 'transfer',
  balances: 'balance',
  trades: 'trade',
}
