import { computed, type ComputedRef } from 'vue'
import { catalogList, useCatalog, type Account } from '../catalog'
import { isKnownInstrumentFor } from '../instrumentCache'
import { catalogCtx } from './ctx'
import type { ItemCtx } from './types'

// 卡片與修改彈窗共用的項目環境：目錄取自 useCatalog（載入中「…」、失敗「（無法讀取）」），
// 標的判斷取自共用的標的快取（清單未知時不要求新標的欄位），事件資訊取自目前的事件
export function useItemCtx(ev: () => { status: string; occurred_on: string } | null | undefined): ComputedRef<ItemCtx> {
  const catalog = useCatalog()
  return computed(() => {
    const accounts = catalogList<Account>(catalog.accounts)
    const e = ev()
    return catalogCtx(
      {
        expenseCats: catalogList(catalog.expense),
        incomeCats: catalogList(catalog.income),
        budgetCats: catalogList(catalog.budget),
        tagCats: catalogList(catalog.tag),
        accounts,
      },
      {
        status: e?.status ?? 'draft',
        occurredOn: e?.occurred_on ?? '',
        isKnownInstrument: isKnownInstrumentFor(Array.isArray(accounts) ? accounts : []),
      },
    )
  })
}
