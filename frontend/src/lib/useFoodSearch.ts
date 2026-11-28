import { computed, onScopeDispose, ref, watch, type ComputedRef, type Ref } from 'vue'
import { searchFoods, type Food } from './diet'
import { errorMessage } from './notice'

export interface FoodSearch {
  q: Ref<string>
  items: Ref<Food[]>
  hasMore: ComputedRef<boolean>
  loading: Ref<boolean>
  loadingMore: Ref<boolean>
  error: Ref<string>
  loadMoreError: Ref<string>
  loadMore(): Promise<void>
  reload(): Promise<void>
  reset(): void
}

// 食品分頁搜尋狀態：關鍵字變更 250ms 後重查第一頁，「載入更多」以目前筆數為 offset 追加並依 id 去重。
// 每次重查遞增序號，序號不同的回應（舊關鍵字的第一頁或下一頁）一律丟棄。
// emptyQuery 為 none 時空白關鍵字清空結果、不發請求；list 時照查（列出全部）。
export function useFoodSearch(opts: {
  pageSize: number
  scope: () => 'mine' | 'all'
  emptyQuery: 'none' | 'list'
}): FoodSearch {
  const q = ref('')
  const items = ref<Food[]>([])
  const more = ref(false)
  const loading = ref(false)
  const loadingMore = ref(false)
  const error = ref('')
  const loadMoreError = ref('')
  let seq = 0
  let timer: ReturnType<typeof setTimeout> | undefined

  // 第一頁載入中時不提供載入更多
  const hasMore = computed(() => more.value && !loading.value)

  function clear() {
    items.value = []
    more.value = false
    error.value = ''
    loadMoreError.value = ''
  }

  async function reload(): Promise<void> {
    clearTimeout(timer)
    const mine = ++seq
    const keyword = q.value.trim()
    loadingMore.value = false
    if (!keyword && opts.emptyQuery === 'none') {
      loading.value = false
      clear()
      return
    }
    loading.value = true
    error.value = ''
    loadMoreError.value = ''
    try {
      const r = await searchFoods(keyword, { limit: opts.pageSize, scope: opts.scope() })
      if (mine !== seq) return
      items.value = r.foods
      more.value = r.hasMore
    } catch (e) {
      if (mine !== seq) return
      items.value = []
      more.value = false
      error.value = errorMessage(e)
    } finally {
      if (mine === seq) loading.value = false
    }
  }

  async function loadMore(): Promise<void> {
    if (loadingMore.value || !hasMore.value) return
    const mine = seq
    loadingMore.value = true
    loadMoreError.value = ''
    try {
      const r = await searchFoods(q.value.trim(), {
        limit: opts.pageSize,
        scope: opts.scope(),
        offset: items.value.length,
      })
      if (mine !== seq) return
      const seen = new Set(items.value.map((f) => f.id))
      items.value = [...items.value, ...r.foods.filter((f) => !seen.has(f.id))]
      more.value = r.hasMore
    } catch (e) {
      if (mine !== seq) return
      loadMoreError.value = errorMessage(e)
    } finally {
      if (mine === seq) loadingMore.value = false
    }
  }

  function reset() {
    clearTimeout(timer)
    seq++
    q.value = ''
    loading.value = false
    loadingMore.value = false
    clear()
  }

  watch(q, () => {
    clearTimeout(timer)
    seq++
    timer = setTimeout(() => void reload(), 250)
  })

  onScopeDispose(() => clearTimeout(timer))

  return { q, items, hasMore, loading, loadingMore, error, loadMoreError, loadMore, reload, reset }
}
