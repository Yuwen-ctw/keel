import { reactive, ref } from 'vue'
import { ApiError } from './api'

// 表單送出：後端錯誤的 field 若是表單上的欄位就顯示在該欄位下方，否則顯示在表單上方；訊息照後端原文
export function useFormErrors(known: string[]) {
  const errors = reactive<Record<string, string>>({})
  const general = ref('')
  const busy = ref(false)

  function clear(): void {
    for (const k of Object.keys(errors)) delete errors[k]
    general.value = ''
  }

  function fail(e: unknown): void {
    const err = e instanceof ApiError ? e : new ApiError(0, 'internal', '發生錯誤，請稍後再試')
    if (err.field && known.includes(err.field)) errors[err.field] = err.message
    else general.value = err.message
  }

  // 成功回傳 true；失敗記錄錯誤並回傳 false
  async function run(fn: () => Promise<unknown>): Promise<boolean> {
    clear()
    busy.value = true
    try {
      await fn()
      return true
    } catch (e) {
      fail(e)
      return false
    } finally {
      busy.value = false
    }
  }

  return { errors, general, busy, clear, fail, run }
}
