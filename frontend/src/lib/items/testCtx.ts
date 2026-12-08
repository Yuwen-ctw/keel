import type { Account, Category } from '../catalog'
import type { Food } from '../diet'
import type { ItemCtx } from './types'

// 測試共用的環境：目錄、帳戶與食品快取
const cat = (id: string, name: string, parent: string | null = null): Category => ({
  id, kind: 'expense', name, parent_id: parent, status: 'active', merged_into: null,
})
export const testAccounts: Account[] = [
  { id: 'a1', name: '永豐', currency: 'TWD', status: 'open', type: 'bank' },
  { id: 'a2', name: '富邦美元', currency: 'USD', status: 'open', type: 'bank' },
]
export function makeTestCtx(over: Partial<ItemCtx> = {}, foods: Record<string, Food | null> = {}): ItemCtx {
  return {
    expenseCats: [cat('c0', '生活'), cat('c1', '吃', 'c0'), cat('c2', '交通')],
    incomeCats: [cat('i1', '薪資')],
    budgetCats: [cat('b1', '餐費')],
    tagCats: [cat('t1', '外食'), cat('t2', '公司')],
    accounts: testAccounts,
    accountName: (id) => testAccounts.find((a) => a.id === id)?.name ?? '帳戶',
    accountCurrency: (id) => (testAccounts.find((a) => a.id === id)?.currency === 'USD' ? 'USD' : 'TWD'),
    isKnownInstrument: () => false,
    food: (id) => foods[id],
    status: 'draft',
    occurredOn: '2026-12-08',
    ...over,
  }
}
