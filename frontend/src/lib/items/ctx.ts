import type { Account, CatalogList } from '../catalog'
import { accountCurrencyOf } from '../financeLines'
import { cachedFood } from '../foodCache'
import type { ItemCtx } from './types'

// 不引用 registry：欄位區引用這個模組，而 registry 引用欄位區

// 環境的目錄部分：未提供的清單視為載入中（名稱顯示「…」）
export interface CtxLists {
  expenseCats?: CatalogList
  incomeCats?: CatalogList
  budgetCats?: CatalogList
  tagCats?: CatalogList
  accounts?: Account[] | null | 'failed'
}

// 由目錄清單組出項目環境；帳戶名稱與幣別依帳戶清單（載入中與失敗由 nameText 處理，不顯示 UUID）
export function catalogCtx(lists: CtxLists, over: Partial<ItemCtx> = {}): ItemCtx {
  const accounts = lists.accounts ?? null
  const list = Array.isArray(accounts) ? accounts : []
  return {
    expenseCats: lists.expenseCats ?? null,
    incomeCats: lists.incomeCats ?? null,
    budgetCats: lists.budgetCats ?? null,
    tagCats: lists.tagCats ?? null,
    accounts,
    accountName: (id) => list.find((a) => a.id === id)?.name ?? '帳戶',
    accountCurrency: accountCurrencyOf(list),
    isKnownInstrument: () => true,
    food: cachedFood,
    status: 'draft',
    occurredOn: '',
    ...over,
  }
}

// 外框表單送出前驗證用的最小環境：只有帳戶與標的判斷有值，其餘目錄為空
export function lineCtx(accounts: Account[], isKnownInstrument: ItemCtx['isKnownInstrument'] = () => true): ItemCtx {
  return catalogCtx(
    { expenseCats: [], incomeCats: [], budgetCats: [], tagCats: [], accounts },
    { isKnownInstrument, food: () => undefined },
  )
}
