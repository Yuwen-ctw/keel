import type { LineKind } from '../financeLines'
import { DIET_DEFS } from './diet'
import { FINANCE_DEFS } from './finance'
import { MISC_DEFS } from './misc'
import { SETTINGS_DEFS, unknownSettingsDef } from './settings'
import type { FinanceKind, ItemDef, ItemKind, SettingsKind } from './types'

// 不含表單元件的項目定義表：lib 層（修改列、驗證、事件轉接器）用這份，不載入 Vue 欄位元件；
// 表單在 registry 接上
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export const BASE_DEFS: Record<string, ItemDef<any>> = {
  ...FINANCE_DEFS,
  ...DIET_DEFS,
  ...SETTINGS_DEFS,
  ...MISC_DEFS,
}

// 不含表單的定義；未登錄的設定 op 用通用定義，不讓整張卡片壞掉
export function baseDef(kind: ItemKind): ItemDef {
  const def = BASE_DEFS[kind]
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
