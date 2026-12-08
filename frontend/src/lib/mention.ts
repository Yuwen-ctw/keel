// 食品引用：輸入框的 @ 觸發偵測與顯示文字（對話輸入框與飲食表單共用）

const MAX_QUERY = 20

// 游標前、同一行中最後一個 @ 到游標之間沒有空白時，@ 之後的文字為關鍵字（1–20 字）；否則為 null。
// start 為 @ 的位置
export function mentionQuery(text: string, caret: number): { start: number; query: string } | null {
  const before = text.slice(0, caret)
  const start = before.lastIndexOf('@')
  if (start < 0) return null
  const query = before.slice(start + 1)
  // 空白含換行：換行後的文字不屬於前一行的 @
  if (/\s/.test(query)) return null
  const n = [...query].length
  if (n < 1 || n > MAX_QUERY) return null
  return { start, query }
}

// 引用的顯示文字：「名稱 · 品牌」，沒有品牌只有名稱
export function mentionDisplay(f: { name: string; brand?: string | null }): string {
  return f.brand ? `${f.name} · ${f.brand}` : f.name
}
