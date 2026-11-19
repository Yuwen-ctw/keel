import { ref } from 'vue'
import { api } from './api'

export interface DraftSummary {
  count: number
  expense_total: string
}

// 草稿摘要（待審核徽章、對話頁「尚未入帳」提示共用）
export const draftSummary = ref<DraftSummary | null>(null)

export async function refreshDraftSummary(): Promise<void> {
  try {
    draftSummary.value = await api<DraftSummary>('GET', '/v1/events/summary?status=draft')
  } catch {
    // 摘要失敗不打斷畫面；401 已由 api() 處理
  }
}
