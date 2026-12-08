import type { LineKind } from '../financeLines'
import { DIET_DEFS } from './diet'
import { FINANCE_DEFS } from './finance'
import { MISC_DEFS } from './misc'
import { SETTINGS_DEFS, unknownSettingsDef } from './settings'
import type { FinanceKind, ItemDef, ItemKind, SettingsKind } from './types'

// eslint-disable-next-line @typescript-eslint/no-explicit-any
export const ITEM_DEFS: Record<string, ItemDef<any>> = {
  ...FINANCE_DEFS,
  ...DIET_DEFS,
  ...SETTINGS_DEFS,
  ...MISC_DEFS,
}

export function itemDef(kind: ItemKind): ItemDef {
  const def = ITEM_DEFS[kind]
  // 未登錄的設定 op 用通用定義，不讓整張卡片壞掉
  if (!def && kind.startsWith('op:')) return unknownSettingsDef(kind as SettingsKind)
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
