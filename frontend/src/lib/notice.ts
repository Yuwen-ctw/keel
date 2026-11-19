import { ref } from 'vue'

// 全域錯誤提示，由 NoticeBar 顯示
export const notice = ref<string | null>(null)

export function showNotice(message: string): void {
  notice.value = message
}

export function showError(e: unknown): void {
  notice.value = e instanceof Error ? e.message : '發生錯誤，請稍後再試'
}

export function clearNotice(): void {
  notice.value = null
}
