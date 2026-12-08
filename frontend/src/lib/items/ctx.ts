import type { Account } from '../catalog'
import { isLocked } from '../financeLines'
import type { Currency } from '../money'
import { itemDef } from './registry'
import type { FinanceKind, ItemCtx } from './types'

// 外框表單送出前驗證用的最小環境：只有帳戶與標的判斷有值，其餘目錄為空
export function lineCtx(accounts: Account[], isKnownInstrument: ItemCtx['isKnownInstrument'] = () => true): ItemCtx {
  return {
    expenseCats: [],
    incomeCats: [],
    budgetCats: [],
    tagCats: [],
    accounts,
    accountName: (id) => accounts.find((a) => a.id === id)?.name ?? '帳戶',
    accountCurrency: (id) => (accounts.find((a) => a.id === id)?.currency === 'USD' ? 'USD' : 'TWD') as Currency,
    isKnownInstrument,
    food: () => undefined,
    status: 'draft',
    occurredOn: '',
  }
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
