import type { Component } from 'vue'
import BalanceFields from '../../components/fields/BalanceFields.vue'
import BudgetEntryFields from '../../components/fields/BudgetEntryFields.vue'
import ExpenseFields from '../../components/fields/ExpenseFields.vue'
import IncomeFields from '../../components/fields/IncomeFields.vue'
import MealFields from '../../components/fields/MealFields.vue'
import NewFoodFields from '../../components/fields/NewFoodFields.vue'
import SettingsOpFields from '../../components/fields/SettingsOpFields.vue'
import TradeFields from '../../components/fields/TradeFields.vue'
import TransferFields from '../../components/fields/TransferFields.vue'
import type { Account } from '../catalog'
import { isLocked, type LineKind } from '../financeLines'
import { lineCtx } from './ctx'
import { DIET_DEFS } from './diet'
import { FINANCE_DEFS } from './finance'
import { MISC_DEFS } from './misc'
import { SETTINGS_DEFS, unknownSettingsDef } from './settings'
import type { FinanceKind, ItemCtx, ItemDef, ItemKind, SettingsKind } from './types'

// 受控欄位區在這裡接上定義：欄位區會引用各定義模組（比對原值用的欄位文字），
// 定義模組不反過來引用欄位區，避免循環引用
const FORMS: Record<string, Component> = {
  expense: ExpenseFields,
  income: IncomeFields,
  budget_entry: BudgetEntryFields,
  transfer: TransferFields,
  balance: BalanceFields,
  trade: TradeFields,
  meal_entry: MealFields,
  new_food: NewFoodFields,
  // 九種設定 op 都以 SettingsOpFields 編輯（食品 op 內含 FoodFields）
  ...Object.fromEntries(Object.keys(SETTINGS_DEFS).map((kind) => [kind, SettingsOpFields])),
}

// eslint-disable-next-line @typescript-eslint/no-explicit-any
export const ITEM_DEFS: Record<string, ItemDef<any>> = Object.fromEntries(
  Object.entries({ ...FINANCE_DEFS, ...DIET_DEFS, ...SETTINGS_DEFS, ...MISC_DEFS }).map(([kind, def]) => [
    kind,
    FORMS[kind] ? { ...def, form: FORMS[kind] } : def,
  ]),
)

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

// 以項目定義的 validate 驗證一筆明細；鎖定欄位不驗證（值維持原明細）
export function validateLine(
  kind: FinanceKind,
  value: unknown,
  opts: { accounts: Account[]; isKnown?: ItemCtx['isKnownInstrument']; locked?: string[] },
): Record<string, string> {
  const errors = { ...itemDef(kind).validate?.(value, lineCtx(opts.accounts, opts.isKnown)) }
  for (const key of Object.keys(errors)) if (isLocked(opts.locked, key)) delete errors[key]
  return errors
}
