import { reactive } from 'vue'

// 投資組合「已出清」的展開狀態（依市場）：放模組層級，同一次瀏覽內換頁回來仍保持；重新整理才清空
export const closedOpen = reactive<Record<string, boolean>>({})

export function resetClosedOpen(): void {
  for (const k of Object.keys(closedOpen)) delete closedOpen[k]
}
