// 逐項修改的錯誤歸屬（純函式）
import type { ApiError } from './api'

export interface RoutedItemError {
  field?: string
  message: string
}

// 依錯誤欄位（`<prefix>[j].欄位`）判斷屬於哪一項：本項取出欄位名，其他項加上項次與描述。
// removed 為真表示錯誤來自移除請求：後端的 [j] 指送出的、少一項的陣列，
// j >= index 換回原本的 j + 1，且一律是其他項的錯誤（被移除的項目已不在送出內容）
export function routeItemError(
  e: ApiError,
  prefix: string,
  index: number,
  removed: boolean,
  describe: (j: number) => string | null,
): RoutedItemError {
  // 前綴可能含正規表示式的特殊字元，先跳脫
  const escaped = prefix.replace(/[.*+?^$()|[\]\\{}]/g, '\\$&')
  const re = new RegExp('^' + escaped + '\\[(\\d+)\\](?:\\.(.+))?$')
  const m = re.exec(e.field ?? '')
  if (!m) return { message: e.message }
  let j = Number(m[1])
  if (removed && j >= index) j++
  if (removed || j !== index) {
    const d = describe(j)
    return { message: d ? `第 ${j + 1} 項（${d}）：${e.message}` : `第 ${j + 1} 項：${e.message}` }
  }
  if (!m[2]) return { message: e.message }
  return { field: m[2], message: e.message }
}
