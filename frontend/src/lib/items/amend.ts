import type { Amendment, AmendTarget } from '../amendmentEdit'
import { formatDate } from '../dates'
import type { DietAmendment, DietEntry } from '../events'
import { mealRow, mealWhen } from './diet'
import { diffLines } from './format'
import { BASE_DEFS } from './defs'
import type { FinanceKind, ItemCtx, ItemKind, MetaPart, RowView } from './types'

// 修改提案的一項，財務與飲食共用的形狀：修改前內容（草稿為 current、已確認為 before）、
// 要改的欄位與目標的日期。列由目標種類的定義呈現（見 amendRow）
export interface AmendView {
  target: FinanceKind | 'meal_entry'
  action: 'update' | 'void'
  prior?: Record<string, unknown>
  set: Record<string, unknown>
  occurredOn?: string
}

export const AMEND_TARGET_KIND: Record<AmendTarget, FinanceKind> = {
  expense_line: 'expense',
  income_line: 'income',
  budget_entry: 'budget_entry',
  transfer: 'transfer',
  balance_snapshot: 'balance',
  investment_trade: 'trade',
}

export function financeAmendView(a: Amendment): AmendView {
  const prior = a.current ?? a.before
  const on = prior?.occurred_on
  return {
    target: AMEND_TARGET_KIND[a.target as AmendTarget],
    action: a.action === 'void' ? 'void' : 'update',
    prior,
    set: a.set ?? {},
    occurredOn: typeof on === 'string' ? on : undefined,
  }
}

// 飲食修改：set 只含使用者要改的欄位，營養與引用食品的結果在 preview（草稿即時計算、已確認為實際套用），
// 有 preview 時以它為修改後的內容
export function mealAmendView(a: DietAmendment): AmendView {
  const prior = (a.current ?? a.before) as Record<string, unknown> | undefined
  const at = prior?.eaten_at
  return {
    target: 'meal_entry',
    action: a.void ? 'void' : 'update',
    prior,
    set: (a.void ? {} : (a.preview ?? a.set ?? {})) as Record<string, unknown>,
    occurredOn: typeof at === 'string' ? mealWhen(at) : undefined,
  }
}

// 飲食只列使用者看得懂的欄位差異；營養素除熱量（右側數值）外只在展開欄位呈現，來源是結果不是修改
const MEAL_DIFF_KEYS = ['name', 'quantity', 'eaten_at', 'meal_tag', 'note', 'food_id', 'components']

// 列首的粗體日期：記帳為 YYYY-MM-DD，飲食為 YYYY-MM-DD HH:mm
const dateMeta = (on: string): MetaPart => ({ text: `${formatDate(on)}${on.slice(10)}`, strong: true })

// 餘額明細的 delta 是建立時的增減，修改後的畫面只看新餘額
function lineOf(v: AmendView, rec: Record<string, unknown>): Record<string, unknown> {
  if (v.target !== 'balance') return rec
  const { delta: _delta, ...rest } = rec
  return rest
}

// 修改後的內容：目前內容（餘額不含建立時的增減）套用 set；沒有目前內容時為 null。列與卡片展開欄位共用
export function amendAfter(v: AmendView): Record<string, unknown> | null {
  if (!v.prior) return null
  const before = lineOf(v, v.prior)
  const after: Record<string, unknown> = { ...before, ...v.set }
  // 換了引用的食品後，附在目前食品上的名稱與來源不再適用
  if ('food_id' in v.set && v.set.food_id !== before.food_id) {
    delete after.food_name
    delete after.food_owner
  }
  return after
}

// 修改或作廢的一列：以目標種類的 row() 呈現「目前內容套用 set 之後」的樣子，加上差異行
export function amendRow(v: AmendView, ctx: ItemCtx): RowView {
  const def = BASE_DEFS[v.target as ItemKind]
  const verb = v.action === 'void' ? '作廢' : '修改'
  const label = `${verb}${def?.label ?? ''}`
  if (!def || !v.prior) return { label, main: '找不到原紀錄', meta: [], diffs: [], missing: true }

  const before = lineOf(v, v.prior)
  const dated = (r: RowView): MetaPart[] => (v.occurredOn ? [dateMeta(v.occurredOn), ...r.meta] : r.meta)
  // 飲食列的時間已在列首的粗體日期，列本身只留餐別
  const render = (rec: Record<string, unknown>): RowView =>
    v.target === 'meal_entry' ? mealRow(rec as unknown as DietEntry, ctx, false) : def.row(rec, ctx)
  const now = render(before)
  if (v.action === 'void') return { ...now, label, meta: dated(now), diffs: [], struck: true }

  const after = amendAfter(v)!
  const next = render(after)
  const keys = [...new Set(Object.keys(v.set).map((k) => (k === 'unit' ? 'quantity' : k)))]
  const listed = v.target === 'meal_entry' ? keys.filter((k) => MEAL_DIFF_KEYS.includes(k)) : keys

  // 右側數值有變時，原值加刪除線放在新值前，該欄位不再另列差異行
  const amount =
    next.amount && now.amount && next.amount.text !== now.amount.text
      ? { text: next.amount.text, was: now.amount.text }
      : next.amount
  return { ...next, label, amount, meta: dated(next), diffs: diffLines(def, before, after, listed, ctx) }
}
