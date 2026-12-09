import { computed } from 'vue'
import { useCatalog } from '../catalog'
import type { EventDoc } from '../events'

type CatKey = 'expense' | 'income' | 'budget' | 'tag' | 'accounts'
const FINANCE_LISTS: CatKey[] = ['expense', 'income', 'budget', 'tag', 'accounts']
const CATEGORY_LISTS: CatKey[] = ['expense', 'income', 'budget', 'tag']
const CATEGORY_OPS = ['category_create', 'category_merge', 'category_archive', 'budget_rule_create']

// 修改彈窗的目錄需求與錯誤：依事件種類決定表單需要哪些目錄；
// 讀取失敗時給出訊息與重試（彈窗據此停用儲存）
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export function useSheetCatalog(event: () => EventDoc<any>) {
  const catalog = useCatalog()

  const neededLists = computed<CatKey[]>(() => {
    const ev = event()
    switch (ev.kind) {
      case 'general':
      case 'salary':
      case 'amendment':
        return FINANCE_LISTS
      case 'settings_change':
        return ((ev.payload?.settings?.ops ?? []) as { op: string }[]).some((o) => CATEGORY_OPS.includes(o.op))
          ? CATEGORY_LISTS
          : []
      default:
        return []
    }
  })
  const failedLists = computed(() => neededLists.value.map((k) => catalog[k]).filter((r) => r.error.value))
  const catalogError = computed(() => failedLists.value[0]?.error.value?.message ?? '')
  function retryCatalog() {
    for (const r of failedLists.value) void r.reload()
  }

  // 預算的幣別（預算異動修改提案只列同幣別的預算）；預算清單還沒讀到時為 undefined
  function budgetCurrencyOf(id: unknown): string | undefined {
    const b = (catalog.budget.data.value ?? []).find((x) => x.id === id)
    return b ? (b.currency ?? 'TWD') : undefined
  }

  return { catalogError, retryCatalog, budgetCurrencyOf }
}
