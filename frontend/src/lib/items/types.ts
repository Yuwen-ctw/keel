import type { Component } from 'vue'
import type { Account, CatalogList } from '../catalog'
import type { Food } from '../diet'
import type { Currency } from '../money'

export type FinanceKind = 'expense' | 'income' | 'budget_entry' | 'transfer' | 'balance' | 'trade'
export type SettingsKind = `op:${string}` // op:category_create 等九種
export type ItemKind = FinanceKind | 'meal_entry' | 'new_food' | SettingsKind | 'batch_row' | 'account_diff'

// 項目列、展開欄位與表單共用的環境：目錄資料與事件資訊
export interface ItemCtx {
  expenseCats: CatalogList
  incomeCats: CatalogList
  budgetCats: CatalogList
  tagCats: CatalogList
  accounts: Account[] | null | 'failed'
  accountName(id: string): string
  accountCurrency(id: string): Currency
  // 代號在該帳戶市場（台幣帳戶 TW、美元帳戶 US）是否已有標的
  isKnownInstrument(accountId: string, symbol: string): boolean
  food(id: string): Food | null | undefined // undefined = 讀取中（lib/foodCache）
  status: 'draft' | 'confirmed' | 'discarded' | string
  occurredOn: string
}

export interface MetaPart {
  text: string
  strong?: boolean
  tone?: 'info' | 'warn'
}
export interface DiffLine {
  label: string
  from: string
  to: string
}
export interface RowView {
  label: string
  main: string
  amount?: { text: string; was?: string } // was：舊值（刪除線）
  meta: MetaPart[]
  diffs: DiffLine[]
  struck?: boolean
  missing?: boolean
  checked?: boolean
  checkLabel?: string // 非批次列的勾選文字（新食品「加入食品資料庫」）
  disabled?: boolean
}

export interface FieldSpec<T> {
  key: string
  label: string
  text(v: T, ctx: ItemCtx): string
  show?(v: T, ctx: ItemCtx): boolean
}

// T：列與欄位文字使用的形狀；F：受控欄位區的表單值（多數種類與 T 相同，飲食紀錄為 MealFormValue）
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export interface ItemDef<T = any, F = T> {
  kind: ItemKind
  label: string
  row(v: T, ctx: ItemCtx): RowView
  fields: FieldSpec<T>[]
  amountKey?: string // 右側數值對應的欄位鍵（差異時改放 was）
  form?: Component // 受控欄位區（在 registry 接上，定義模組不引用元件）
  view?(f: F): T // 表單值轉成欄位文字使用的形狀；沒有時表單值即為 T
  // 依目錄正規化表單值（例如收入幣別跟著帳戶）；不需要改時回傳原物件。欄位區與彈窗開啟時共用
  normalize?(v: F, ctx: ItemCtx): F
  // target：變更類項目的目標目前值（驗證規則依是否為修改而不同時使用）
  validate?(v: F, ctx: ItemCtx, target?: Record<string, unknown>): Record<string, string>
  blank?(ctx: ItemCtx, siblings: F[]): F
}
