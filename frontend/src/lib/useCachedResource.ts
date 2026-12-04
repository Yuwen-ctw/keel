import { ref, watch, type Ref } from 'vue'
import { ApiError } from './api'
import { cachedGet, peekCache } from './queryCache'

// 有記憶體快取的 GET 資源：有快取就先顯示，再於背景更新。
export function useCachedResource<T>(path: () => string): {
  data: Ref<T | null>
  error: Ref<ApiError | null>
  loading: Ref<boolean>
  reload: () => Promise<void>
} {
  const data = ref<T | null>(null) as Ref<T | null>
  const error = ref<ApiError | null>(null)
  const loading = ref(false)
  const seen = new Set<string>()
  let seq = 0

  function toError(e: unknown): ApiError {
    return e instanceof ApiError ? e : new ApiError(0, 'internal', '發生錯誤，請稍後再試')
  }

  async function fetchFresh(p: string, mine: number, force: boolean): Promise<void> {
    loading.value = true
    error.value = null
    try {
      const result = await cachedGet<T>(p, force)
      if (mine === seq) data.value = result
    } catch (e) {
      if (mine === seq) error.value = toError(e)
    } finally {
      if (mine === seq) loading.value = false
    }
  }

  function load(p: string): void {
    const mine = ++seq
    const cached = peekCache<T>(p)
    if (cached === undefined) {
      seen.add(p)
      data.value = null
      void fetchFresh(p, mine, false)
      return
    }
    data.value = cached
    error.value = null
    loading.value = false
    if (seen.has(p)) return
    seen.add(p)
    // 第一次遇到：背景更新，失敗時保留資料、不設 error
    cachedGet<T>(p)
      .then((result) => {
        if (mine === seq) data.value = result
      })
      .catch(() => undefined)
  }

  async function reload(): Promise<void> {
    const mine = ++seq
    await fetchFresh(path(), mine, true)
  }

  watch(path, load, { immediate: true })
  return { data, error, loading, reload }
}
