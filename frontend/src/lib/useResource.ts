import { ref, type Ref } from 'vue'
import { ApiError } from './api'

export function useResource<T>(load: () => Promise<T>): {
  data: Ref<T | null>
  error: Ref<ApiError | null>
  loading: Ref<boolean>
  reload: () => Promise<void>
} {
  const data = ref<T | null>(null) as Ref<T | null>
  const error = ref<ApiError | null>(null)
  const loading = ref(false)
  let seq = 0

  async function reload(): Promise<void> {
    const mine = ++seq
    loading.value = true
    error.value = null
    try {
      const result = await load()
      if (mine === seq) data.value = result
    } catch (e) {
      if (mine === seq) {
        error.value = e instanceof ApiError ? e : new ApiError(0, 'internal', '發生錯誤，請稍後再試')
      }
    } finally {
      if (mine === seq) loading.value = false
    }
  }

  void reload()
  return { data, error, loading, reload }
}
