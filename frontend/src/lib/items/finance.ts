import type { ExpenseLine } from '../../components/ExpenseForm.vue'
import BalanceFields from '../../components/fields/BalanceFields.vue'
import BudgetEntryFields from '../../components/fields/BudgetEntryFields.vue'
import ExpenseFields from '../../components/fields/ExpenseFields.vue'
import IncomeFields from '../../components/fields/IncomeFields.vue'
import TradeFields from '../../components/fields/TradeFields.vue'
import TransferFields from '../../components/fields/TransferFields.vue'
import { categoryLabel, tagName, type CatalogList } from '../catalog'
import {
  balanceTransition,
  isNegativeBalance,
  type BalanceLine,
  type BudgetEntryLine,
  type IncomeLine,
  type TradeLine,
  type TransferLine,
} from '../financeLines'
import { formatMoney, formatPrice, isZeroMoney, mulDecimals, parseDecimal, signedMoney, sumMoney, type Currency } from '../money'
import { FAILED_TEXT, LOADING_TEXT, nameText } from './format'
import type { FieldSpec, ItemCtx, ItemDef, MetaPart, RowView } from './types'

const DASH = '—'
const empty = (v: unknown): boolean => v === null || v === undefined || v === ''

function newRow(label: string, main: string, partial: Partial<RowView> = {}): RowView {
  return { label, main, meta: [], diffs: [], ...partial }
}
const metaTexts = (...parts: (string | false | null | undefined)[]): MetaPart[] =>
  parts.filter((p): p is string => !!p).map((text) => ({ text }))

// ---- 目錄名稱 ----

const catText = (list: CatalogList, id: string): string => nameText(list, () => categoryLabel(list, id))
const acctText = (ctx: ItemCtx, id: string): string => nameText(ctx.accounts, () => ctx.accountName(id))

// 標籤：載入中或失敗時只回一個符號，不逐一顯示 id
function tagNames(ctx: ItemCtx, ids: string[]): string[] {
  if (ids.length === 0) return []
  if (ctx.tagCats === 'failed') return [FAILED_TEXT]
  if (!ctx.tagCats) return [LOADING_TEXT]
  return ids.map((id) => tagName(ctx.tagCats, id))
}

// 列上的標籤：已載入時加 #，載入中或失敗時為單一符號
function tagMeta(ctx: ItemCtx, ids: string[]): string[] {
  const loaded = Array.isArray(ctx.tagCats)
  return tagNames(ctx, ids).map((t) => (loaded ? `#${t}` : t))
}

// 預算異動與支出預算的幣別：明細有 currency 就用，否則依預算分類的幣別
function budgetCurrency(ctx: ItemCtx, budgetId: string, explicit?: string): Currency {
  if (explicit === 'USD' || explicit === 'TWD') return explicit
  const list = ctx.budgetCats
  if (!list || list === 'failed') return 'TWD'
  return list.find((c) => c.id === budgetId)?.currency === 'USD' ? 'USD' : 'TWD'
}

const firstActive = (list: CatalogList): string =>
  !list || list === 'failed' ? '' : (list.find((c) => c.status !== 'archived')?.id ?? '')

function openAccounts(ctx: ItemCtx, type?: string) {
  const list = Array.isArray(ctx.accounts) ? ctx.accounts : []
  return list.filter((a) => a.status !== 'closed' && (!type || a.type === type))
}

// ---- 金額 ----

// 投資交易成交總額：股數絕對值 × 單價 + 手續費 + 稅（賣出的股數為負）；任一數值格式不符為 null
export function tradeTotal(x: Pick<TradeLine, 'quantity' | 'price' | 'fee' | 'tax'>): string | null {
  const fee = x.fee || '0'
  const tax = x.tax || '0'
  const gross = mulDecimals(x.quantity.trim().replace(/^-/, ''), x.price)
  if (gross === null || !parseDecimal(fee) || !parseDecimal(tax)) return null
  return sumMoney([gross, fee, tax])
}

// ---- 驗證 ----

function requireAmount(amount: string): Record<string, string> {
  const e: Record<string, string> = {}
  if (amount.trim() === '') e.amount = '請輸入金額'
  return e
}

// ---- 欄位 ----

type Text<T> = (v: T, ctx: ItemCtx) => string
const field = <T>(key: string, label: string, text: Text<T>, show?: FieldSpec<T>['show']): FieldSpec<T> => ({
  key,
  label,
  text,
  show,
})
// 空值顯示「—」
const dashed =
  <T>(get: (v: T, ctx: ItemCtx) => unknown, fmt: (raw: string, v: T, ctx: ItemCtx) => string = (r) => r): Text<T> =>
  (v, ctx) => {
    const raw = get(v, ctx)
    return empty(raw) ? DASH : fmt(String(raw), v, ctx)
  }
const plain = <T>(key: keyof T & string): Text<T> => dashed<T>((v) => v[key])
const filled = <T>(key: keyof T & string): FieldSpec<T>['show'] => (v) => !empty(v[key])

const BUDGET_KIND_TEXT: Record<string, string> = { allocation: '撥入', withdrawal: '提領', move: '移轉' }
const budgetKindText = (k: string): string => BUDGET_KIND_TEXT[k] ?? k

// ---- 支出 ----

const expenseMoney = (x: ExpenseLine) => formatMoney(x.amount, { currency: x.currency })
const budgetName = (ctx: ItemCtx, id: string) => catText(ctx.budgetCats, id)

export const expenseDef: ItemDef<ExpenseLine> = {
  kind: 'expense',
  label: '支出',
  form: ExpenseFields,
  amountKey: 'amount',
  row(x, ctx) {
    const desc = [x.merchant, x.item].filter(Boolean).join(' · ')
    const category = x.category_id ? catText(ctx.expenseCats, x.category_id) : ''
    const main = desc || category || '支出'
    return newRow('支出', main, {
      amount: { text: expenseMoney(x) },
      meta: metaTexts(
        desc && category,
        ...tagMeta(ctx, x.tag_ids ?? []),
        x.budget_override_id ? `預算 ${budgetName(ctx, String(x.budget_override_id))}` : '',
        x.note,
      ),
    })
  },
  fields: [
    field('amount', '金額', dashed((x) => x.amount, (_r, x) => expenseMoney(x))),
    field('merchant', '店家', plain('merchant')),
    field('item', '品項', plain('item')),
    field('category_id', '分類', dashed((x) => x.category_id, (r, _x, ctx) => catText(ctx.expenseCats, r))),
    field('tag_ids', '標籤', (x, ctx) => tagNames(ctx, x.tag_ids ?? []).join('、') || DASH),
    field('budget_override_id', '預算', dashed((x) => x.budget_override_id, (r, _x, ctx) => budgetName(ctx, r))),
    field('note', '備註', plain('note'), filled('note')),
  ],
  validate: (x) => requireAmount(x.amount),
  blank: (ctx) => ({
    amount: '',
    currency: 'TWD',
    category_id: firstActive(ctx.expenseCats),
    merchant: '',
    item: '',
    note: '',
    tag_ids: [],
    budget_override_id: null,
  }),
}

// ---- 收入 ----

const incomeMoney = (x: IncomeLine, sign = false) => formatMoney(x.amount, { currency: x.currency, sign })

export const incomeDef: ItemDef<IncomeLine> = {
  kind: 'income',
  label: '收入',
  form: IncomeFields,
  amountKey: 'amount',
  row(x, ctx) {
    const category = x.category_id ? catText(ctx.incomeCats, x.category_id) : ''
    const main = x.note || category || '收入'
    return newRow('收入', main, {
      amount: { text: incomeMoney(x, true) },
      meta: metaTexts(x.note && category, x.account_id && `入帳 ${acctText(ctx, x.account_id)}`),
    })
  },
  fields: [
    field('amount', '金額', dashed((x) => x.amount, (_r, x) => incomeMoney(x))),
    field('category_id', '分類', dashed((x) => x.category_id, (r, _x, ctx) => catText(ctx.incomeCats, r))),
    field('account_id', '入帳帳戶', dashed((x) => x.account_id, (r, _x, ctx) => acctText(ctx, r))),
    field('note', '備註', plain('note'), filled('note')),
  ],
  validate: (x) => requireAmount(x.amount),
  blank: (ctx) => ({
    amount: '',
    currency: 'TWD',
    category_id: firstActive(ctx.incomeCats),
    account_id: null,
    note: '',
  }),
}

// ---- 預算異動 ----

const budgetEntryMoney = (x: BudgetEntryLine, ctx: ItemCtx) =>
  formatMoney(x.amount, { currency: budgetCurrency(ctx, x.budget_id, x.currency) })

export const budgetEntryDef: ItemDef<BudgetEntryLine> = {
  kind: 'budget_entry',
  label: '預算異動',
  form: BudgetEntryFields,
  amountKey: 'amount',
  row(x, ctx) {
    return newRow('預算異動', x.budget_id ? budgetName(ctx, x.budget_id) : '預算異動', {
      amount: { text: budgetEntryMoney(x, ctx) },
      meta: metaTexts(budgetKindText(x.kind), x.note),
    })
  },
  fields: [
    field('budget_id', '預算', dashed((x) => x.budget_id, (r, _x, ctx) => budgetName(ctx, r))),
    field('kind', '類型', dashed((x) => x.kind, (r) => budgetKindText(r))),
    field('amount', '金額', dashed((x) => x.amount, (_r, x, ctx) => budgetEntryMoney(x, ctx))),
    field('note', '備註', plain('note'), filled('note')),
  ],
  validate: (x) => requireAmount(x.amount),
  blank: (ctx) => ({
    budget_id: ctx.budgetCats && ctx.budgetCats !== 'failed'
      ? (ctx.budgetCats.find((b) => b.status === 'active' && !b.merged_into)?.id ?? '')
      : '',
    kind: 'allocation',
    amount: '',
    note: '',
  }),
}

// ---- 轉移 ----

const transferFrom = (x: TransferLine, ctx: ItemCtx) =>
  formatMoney(x.amount_from, { currency: ctx.accountCurrency(x.from_account_id) })
const transferTo = (x: TransferLine, ctx: ItemCtx) =>
  formatMoney(x.amount_to, { currency: ctx.accountCurrency(x.to_account_id) })
const crossCurrency = (x: TransferLine, ctx: ItemCtx) =>
  !!x.from_account_id && !!x.to_account_id && ctx.accountCurrency(x.from_account_id) !== ctx.accountCurrency(x.to_account_id)

export const transferDef: ItemDef<TransferLine> = {
  kind: 'transfer',
  label: '轉移',
  form: TransferFields,
  amountKey: 'amount_from',
  row(x, ctx) {
    const cross = crossCurrency(x, ctx)
    return newRow('轉移', `${acctText(ctx, x.from_account_id)} → ${acctText(ctx, x.to_account_id)}`, {
      amount: { text: cross ? `${transferFrom(x, ctx)} → ${transferTo(x, ctx)}` : transferFrom(x, ctx) },
      meta: metaTexts(cross && x.fx_rate && `匯率 ${x.fx_rate}`, x.note),
    })
  },
  fields: [
    field('from_account_id', '轉出帳戶', dashed((x) => x.from_account_id, (r, _x, ctx) => acctText(ctx, r))),
    field('to_account_id', '轉入帳戶', dashed((x) => x.to_account_id, (r, _x, ctx) => acctText(ctx, r))),
    field('amount_from', '轉出金額', dashed((x) => x.amount_from, (_r, x, ctx) => transferFrom(x, ctx))),
    field('amount_to', '轉入金額', dashed((x) => x.amount_to, (_r, x, ctx) => transferTo(x, ctx)), (x, ctx) => crossCurrency(x, ctx)),
    field('fx_rate', '匯率', plain('fx_rate'), (x, ctx) => crossCurrency(x, ctx) && !empty(x.fx_rate)),
    field('note', '備註', plain('note'), filled('note')),
  ],
  validate(x, ctx) {
    const e: Record<string, string> = {}
    if (x.to_account_id === '') e.to_account_id = '請選擇轉入帳戶'
    if (x.amount_from.trim() === '') e.amount_from = '請輸入金額'
    if (crossCurrency(x, ctx) && x.amount_to.trim() === '') e.amount_to = '請輸入轉入金額'
    return e
  },
  blank(ctx) {
    const open = openAccounts(ctx)
    const from = open[0]
    const to = open.find((a) => a.id !== from?.id && a.currency === from?.currency) ?? open.find((a) => a.id !== from?.id)
    return { from_account_id: from?.id ?? '', to_account_id: to?.id ?? '', amount_from: '', amount_to: '', fx_rate: null, note: '' }
  },
}

// ---- 餘額 ----

const balanceMoney = (x: BalanceLine, ctx: ItemCtx) => (m: string) =>
  formatMoney(m, { currency: ctx.accountCurrency(x.account_id) })

export const balanceDef: ItemDef<BalanceLine> = {
  kind: 'balance',
  label: '餘額',
  form: BalanceFields,
  amountKey: 'amount',
  row(x, ctx) {
    const money = balanceMoney(x, ctx)
    const hasDelta = x.delta != null
    // 已捨棄的草稿沒有可信的餘額基準，只顯示增減
    const deltaOnly = ctx.status === 'discarded'
    const meta: MetaPart[] = []
    // 給增減時列「餘額 原 → 新」；範本的扣款沒有新餘額，不列
    if (hasDelta && !deltaOnly && x.amount.trim() !== '') {
      meta.push({ text: `餘額 ${balanceTransition(x, money)}`, tone: isNegativeBalance(x) ? 'warn' : undefined })
    }
    const amount = hasDelta ? signedMoney(String(x.delta), money) : money(x.amount)
    return newRow('餘額', acctText(ctx, x.account_id), { amount: { text: amount }, meta })
  },
  fields: [
    field('account_id', '帳戶', dashed((x) => x.account_id, (r, _x, ctx) => acctText(ctx, r))),
    field('delta', '增減', dashed((x) => x.delta, (r, x, ctx) => signedMoney(r, balanceMoney(x, ctx))), (x) => x.delta != null),
    field('amount', '餘額', dashed((x) => x.amount, (r, x, ctx) => balanceMoney(x, ctx)(r))),
  ],
  validate(x) {
    if (x.delta != null) {
      const e: Record<string, string> = {}
      if (String(x.delta).trim() === '') e.delta = '請輸入增減金額'
      return e
    }
    return requireAmount(x.amount)
  },
  blank: (ctx) => ({ account_id: openAccounts(ctx)[0]?.id ?? '', amount: '' }),
}

// ---- 投資交易 ----

const tradePrice = (x: TradeLine, ctx: ItemCtx, v: string) =>
  formatPrice(v, { currency: ctx.accountCurrency(x.account_id) })
const isZeroish = (s: string | undefined) => !s || isZeroMoney(s)

const totalText = (x: TradeLine, ctx: ItemCtx): string => {
  const total = tradeTotal(x)
  return total === null ? DASH : formatMoney(total, { currency: ctx.accountCurrency(x.account_id) })
}

export const tradeDef: ItemDef<TradeLine> = {
  kind: 'trade',
  label: '投資交易',
  form: TradeFields,
  row(x, ctx) {
    const sell = x.quantity.trim().startsWith('-')
    const main = [x.symbol, x.name].filter(Boolean).join(' ') || '投資交易'
    return newRow('投資交易', main, {
      amount: { text: totalText(x, ctx) },
      meta: metaTexts(
        `${sell ? '賣出' : '買進'} ${sell ? x.quantity.trim().slice(1) : x.quantity} 股 × ${tradePrice(x, ctx, x.price)}`,
        !isZeroish(x.fee) && `手續費 ${tradePrice(x, ctx, x.fee)}`,
        !isZeroish(x.tax) && `稅 ${tradePrice(x, ctx, x.tax)}`,
        x.account_id && acctText(ctx, x.account_id),
        x.note,
      ),
    })
  },
  fields: [
    field('account_id', '帳戶', dashed((x) => x.account_id, (r, _x, ctx) => acctText(ctx, r))),
    field('symbol', '代號', plain('symbol')),
    field('name', '名稱', plain('name'), filled('name')),
    field('quantity', '數量', plain('quantity')),
    field('price', '價格', dashed((x) => x.price, (r, x, ctx) => tradePrice(x, ctx, r))),
    field('fee', '手續費', dashed((x) => x.fee, (r, x, ctx) => tradePrice(x, ctx, r))),
    field('tax', '稅', dashed((x) => x.tax, (r, x, ctx) => tradePrice(x, ctx, r))),
    field('note', '備註', plain('note'), filled('note')),
  ],
  validate(x, ctx) {
    const e: Record<string, string> = {}
    if (x.quantity.trim() === '') e.quantity = '請輸入數量'
    if (x.price.trim() === '') e.price = '請輸入價格'
    // 代號在該帳戶市場還沒有標的時，需要名稱與類別
    if ((x.symbol ?? '').trim() !== '' && !ctx.isKnownInstrument(x.account_id, x.symbol ?? '')) {
      if ((x.name ?? '').trim() === '') e.name = '請輸入名稱'
      if (!x.asset_class) e.asset_class = '請選擇類別'
    }
    return e
  },
  blank: (ctx) => ({
    account_id: openAccounts(ctx, 'brokerage')[0]?.id ?? '',
    symbol: '',
    quantity: '',
    price: '',
    fee: '0',
    tax: '0',
    note: '',
  }),
}

export const FINANCE_DEFS = {
  expense: expenseDef,
  income: incomeDef,
  budget_entry: budgetEntryDef,
  transfer: transferDef,
  balance: balanceDef,
  trade: tradeDef,
}
