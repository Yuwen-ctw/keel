import { ref } from 'vue'
import { api } from './api'
import type { Currency } from './money'

export interface DraftSummary {
  count: number
  // 草稿支出依幣別分列（台幣在前），不換算、不跨幣別相加
  expense_totals: { currency: Currency; amount: string }[]
}

// 草稿摘要（待審核徽章、對話頁「尚未確認」提示共用）
export const draftSummary = ref<DraftSummary | null>(null)

export async function refreshDraftSummary(): Promise<void> {
  try {
    draftSummary.value = await api<DraftSummary>('GET', '/v1/events/summary?status=draft')
  } catch {
    // 摘要失敗不打斷畫面；401 已由 api() 處理
  }
}
