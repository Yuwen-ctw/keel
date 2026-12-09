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
import type { LineKind } from '../financeLines'
import { BASE_DEFS } from './defs'
import { SETTINGS_DEFS, unknownSettingsDef } from './settings'
import type { FinanceKind, ItemDef, ItemKind, SettingsKind } from './types'

// 登錄表：定義（defs，不含元件）接上受控欄位區。欄位區會引用各定義模組（比對原值用的欄位文字），
// 定義模組不反過來引用欄位區，避免循環引用；不需要表單的 lib 程式改用 defs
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
  Object.entries(BASE_DEFS).map(([kind, def]) => [kind, FORMS[kind] ? { ...def, form: FORMS[kind] } : def]),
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
