import { isZeroMoney, negateMoney, signedMoney, sumMoney, type Currency } from './money'

export type LineKind = 'expenses' | 'incomes' | 'budget_entries' | 'transfers' | 'balances' | 'trades'

// 可編輯明細的固定順序
export const LINE_KINDS: LineKind[] = ['expenses', 'incomes', 'budget_entries', 'transfers', 'balances', 'trades']

export interface ExpenseLine {
  amount: string
  currency?: Currency
  merchant: string
  item: string
  note: string
  category_id: string
  tag_ids: string[]
  budget_override_id?: string | null
  [k: string]: unknown
}

export interface IncomeLine {
  amount: string
  currency?: Currency
  category_id: string
  account_id: string | null
  note: string
  [k: string]: unknown
}

export interface BalanceLine {
  account_id: string
  amount: string
  delta?: string | null
  before?: string | null
  prev_amount?: string | null
  balance_on?: string | null
  [k: string]: unknown
}

export interface BudgetEntryLine {
  budget_id: string
  amount: string
  kind: 'allocation' | 'withdrawal' | 'move' | string
  note: string
  currency?: Currency
  [k: string]: unknown
}

export interface TransferLine {
  from_account_id: string
  to_account_id: string
  amount_from: string
  amount_to: string
  fx_rate: string | null
  note: string
  [k: string]: unknown
}

export interface TradeLine {
  account_id: string
  symbol?: string
  name?: string
  asset_class?: string
  new_instrument?: boolean
  quantity: string
  price: string
  fee: string
  tax: string
  note: string
  [k: string]: unknown
}

export interface Finance {
  expenses?: ExpenseLine[]
  incomes?: IncomeLine[]
  budget_entries?: BudgetEntryLine[]
  transfers?: TransferLine[]
  balances?: BalanceLine[]
  trades?: TradeLine[]
  amendments?: unknown[]
}

export interface LineRef {
  kind: LineKind
  index: number
}

// 依 LINE_KINDS 順序列出所有可編輯明細
export function editableLines(f: Finance): LineRef[] {
  const out: LineRef[] = []
  for (const kind of LINE_KINDS) {
    const arr = f[kind] as unknown[] | undefined
    for (let index = 0; index < (arr?.length ?? 0); index++) out.push({ kind, index })
  }
  return out
}

// 有修正項目或一般餘額快照（不帶 delta）的草稿，不能轉成範本
export function hasFixedLines(f: Finance): boolean {
  return (f.amendments?.length ?? 0) > 0 || (f.balances ?? []).some((b) => b.delta == null)
}

// 可存成範本的扣款草稿：所有餘額都是扣款快照、至少有一筆支出、沒有修正項目
export function isDeductionTemplate(f: Finance): boolean {
  const balances = f.balances ?? []
  return (
    balances.length > 0 &&
    balances.every((b) => b.delta != null) &&
    (f.expenses?.length ?? 0) > 0 &&
    (f.amendments?.length ?? 0) === 0
  )
}

// 餘額的原本值：已確認取 prev_amount，草稿取 before；都沒有為 null
export function priorBalance(x: Pick<BalanceLine, 'prev_amount' | 'before'>): string | null {
  return x.prev_amount ?? x.before ?? null
}

// 新餘額為負（0 不算）
export function isNegativeBalance(x: Pick<BalanceLine, 'amount'>): boolean {
  return x.amount.trim().startsWith('-') && !isZeroMoney(x.amount)
}

// 「原 → 新」：沒有原本值時原本顯示為「無」
export function balanceTransition(x: BalanceLine, money: (amount: string) => string): string {
  const orig = priorBalance(x)
  return `${orig == null ? '無' : money(orig)} → ${money(x.amount)}`
}

// 餘額列的顯示：原本值取 prev_amount（已確認）或 before（草稿）；扣款快照一律顯示原本 → 改為與差額
export function balanceText(
  x: BalanceLine,
  money: (amount: string) => string,
  opts: { deltaOnly?: boolean } = {},
): { label: '餘額' | '扣款'; text: string; negative: boolean } {
  // 範本沒有餘額基準：扣款只顯示差額，一般快照（理論上不會出現）只顯示金額
  if (opts.deltaOnly) {
    if (x.delta != null) return { label: '扣款', text: signedMoney(String(x.delta), money), negative: false }
    return { label: '餘額', text: money(x.amount), negative: false }
  }
  const orig = priorBalance(x)
  const negative = isNegativeBalance(x)
  const diff = () => {
    const d = orig == null ? String(x.delta) : sumMoney([x.amount, negateMoney(orig)])
    return `（${signedMoney(d, money)}）`
  }
  if (x.delta != null) {
    return { label: '扣款', text: `${balanceTransition(x, money)}${diff()}`, negative }
  }
  if (orig != null) return { label: '餘額', text: `${money(orig)} → ${money(x.amount)}${diff()}`, negative }
  return { label: '餘額', text: money(x.amount), negative }
}

export function canSaveAsTemplate(ev: {
  kind: string
  status: string
  payload?: Record<string, unknown>
}): boolean {
  if (ev.status !== 'draft') return false
  if (ev.kind !== 'general' && ev.kind !== 'salary') return false
  const payload = ev.payload
  if (!payload) return false
  const keys = Object.keys(payload)
  if (keys.length !== 1 || keys[0] !== 'finance') return false
  const finance = payload.finance as Finance | null | undefined
  if (!finance || typeof finance !== 'object') return false
  if (hasFixedLines(finance)) return false
  if ((finance.balances?.length ?? 0) > 0 && !isDeductionTemplate(finance)) return false
  return editableLines(finance).length >= 1
}

// 與後端 recurring.NextOn 相同：from 所在月 1 日加 everyMonths 個月，日取 min(anchorDay, 該月天數)，UTC 計算
export function nextPeriod(anchorDay: number, everyMonths: number, from: string): string {
  const [y, m] = from.split('-').map(Number)
  const first = new Date(Date.UTC(y, m - 1 + everyMonths, 1))
  const year = first.getUTCFullYear()
  const month = first.getUTCMonth()
  const daysInMonth = new Date(Date.UTC(year, month + 1, 0)).getUTCDate()
  const day = Math.min(anchorDay, daysInMonth)
  return `${year}-${String(month + 1).padStart(2, '0')}-${String(day).padStart(2, '0')}`
}

const NAME_MAX = 50

// 範本預設名稱：備註優先，否則第一筆明細的標籤；最多 50 個字元
export function defaultTemplateName(
  note: string,
  f: Finance,
  labels: (ref: LineRef) => string,
): string {
  let name = note.trim()
  if (!name) {
    const first = editableLines(f)[0]
    name = first ? labels(first).trim() : ''
  }
  return Array.from(name).slice(0, NAME_MAX).join('')
}

export function isLocked(locked: string[] | undefined, name: string): boolean {
  return locked?.includes(name) ?? false
}

// 鎖定欄位送出時維持原明細的值，不受表單整理後的結果影響
export function applyLocked<T extends object>(out: T, line: object, locked?: string[]): T {
  const result = { ...out } as Record<string, unknown>
  const src = line as Record<string, unknown>
  for (const k of locked ?? []) {
    if (k in src) result[k] = src[k]
    else delete result[k]
  }
  return result as T
}

// 手動新增送出的扣款：只帶 delta，由伺服器依當下餘額算出 amount
export interface BalanceDeltaLine {
  account_id: string
  delta: string
}
export type ManualFinancePayload = Omit<Finance, 'balances'> & { balances?: BalanceDeltaLine[] }

// ---- 欄位區、外框表單與項目定義共用的判斷（只此一份） ----

// 增減只限現金帳戶；修改提案鎖定 delta 時只改金額
export function balanceCanDelta(accountType: string | undefined, lockedDelta: boolean): boolean {
  return accountType === 'cash' && !lockedDelta
}

// 餘額明細是否為增減模式：有 delta 值；canDelta 為 false（非現金帳戶或 delta 被鎖定）時一律視為設定餘額
export function balanceDeltaMode(x: { delta?: string | null }, canDelta = true): boolean {
  return x.delta != null && canDelta
}

// 轉移是否跨幣別：兩邊帳戶都已選且幣別不同；accountCurrency 對找不到的帳戶需回傳同一個預設幣別
export function transferCrossCurrency(
  x: Pick<TransferLine, 'from_account_id' | 'to_account_id'>,
  accountCurrency: (id: string) => Currency,
): boolean {
  return !!x.from_account_id && !!x.to_account_id && accountCurrency(x.from_account_id) !== accountCurrency(x.to_account_id)
}

// 投資交易的代號在該帳戶市場還沒有標的（需要填名稱與類別）；未提供 isKnown 時不要求
export function tradeNeedsNew(
  x: Pick<TradeLine, 'account_id' | 'symbol'>,
  isKnown?: (accountId: string, symbol: string) => boolean,
): boolean {
  const symbol = x.symbol ?? ''
  return !!isKnown && symbol.trim() !== '' && !isKnown(x.account_id, symbol)
}

// 收入的幣別以入帳帳戶為準：帳戶在清單中且幣別不同時回傳改過幣別的新物件，否則回傳原物件
// （收入欄位區與修改彈窗共用）
export function withAccountCurrency<T extends Pick<IncomeLine, 'account_id' | 'currency'>>(
  line: T,
  accounts: { id: string; currency: string }[],
): T {
  const c = accounts.find((a) => a.id === line.account_id)?.currency
  return c && c !== (line.currency ?? 'TWD') ? { ...line, currency: c as Currency } : line
}

// 帳戶幣別查詢；找不到帳戶時以 TWD 計
export function accountCurrencyOf(accounts: { id: string; currency: string }[]): (id: string) => Currency {
  return (id) => (accounts.find((a) => a.id === id)?.currency === 'USD' ? 'USD' : 'TWD')
}

// 代號在該帳戶市場（台幣帳戶 TW、美元帳戶 US）是否已有標的；代號不分大小寫。
// 手動新增表單與草稿卡片的項目環境共用；標的清單未載入（null）時都視為沒有
export function knownInstrument(
  accounts: { id: string; currency: string }[],
  instruments: { symbol: string; market: string }[] | null,
): (accountId: string, symbol: string) => boolean {
  return (accountId, symbol) => {
    const market = accountCurrencyOf(accounts)(accountId) === 'USD' ? 'US' : 'TW'
    const s = symbol.trim().toUpperCase()
    return (instruments ?? []).some((i) => i.market === market && i.symbol.toUpperCase() === s)
  }
}
