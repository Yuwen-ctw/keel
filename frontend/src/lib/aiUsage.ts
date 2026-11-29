import { api } from './api'

/** 今日 AI 用量：used 為今天已用的計費 token，limit 為每日上限（0 表示不限制）。 */
export interface TodayUsage {
  used: number
  limit: number
}

/** token 數以 k 為單位、小數一位：123456 → 123.5k。先取整到百位再除，避免浮點誤差。 */
export function formatTokensK(n: number): string {
  return `${(Math.round(n / 100) / 10).toFixed(1)}k`
}

/** 123.5k / 1000.0k；上限為 0 時只顯示已用量。 */
export function formatTodayUsage(u: TodayUsage): string {
  return u.limit > 0 ? `${formatTokensK(u.used)} / ${formatTokensK(u.limit)}` : formatTokensK(u.used)
}

/** 讀取今日 AI 用量並格式化；讀取失敗時為「無法讀取」。 */
export async function fetchTodayUsage(): Promise<string> {
  try {
    return formatTodayUsage(await api<TodayUsage>('GET', '/v1/ai/usage/today'))
  } catch {
    return '無法讀取'
  }
}
