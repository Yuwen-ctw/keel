import { ref } from 'vue'
import { ApiError } from './api'

// 全域錯誤提示，由 NoticeBar 顯示
export const notice = ref<string | null>(null)

export const NETWORK_ERROR = '連線失敗，請稍後再試'

// 給使用者看的錯誤訊息：後端錯誤照原文，其他（如瀏覽器的英文網路錯誤）改用中文
export function errorMessage(e: unknown, fallback = NETWORK_ERROR): string {
  return e instanceof ApiError ? e.message : fallback
}

export function showNotice(message: string): void {
  notice.value = message
}

export function showError(e: unknown): void {
  notice.value = errorMessage(e)
}

export function clearNotice(): void {
  notice.value = null
}
