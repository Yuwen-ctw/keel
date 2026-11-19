import { reactive } from 'vue'

// 事件內容版本：AI 取代或捨棄草稿後，同一個事件可能出現在多則訊息的卡片中。
// 遞增版本號讓所有已掛載、顯示該事件的卡片重新讀取。
export const eventRevision = reactive<Record<string, number>>({})

export function bumpEvents(ids: readonly string[]): void {
  for (const id of ids) eventRevision[id] = (eventRevision[id] ?? 0) + 1
}
