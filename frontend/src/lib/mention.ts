// 食品引用：輸入框的 @ 觸發偵測與顯示文字（對話輸入框與飲食表單共用）

const MAX_QUERY = 20
const MAX_DISPLAY = 100

// 訊息中的行內引用標記：[顯示文字](food:食品 UUID)，與後端 internal/chat 同一個正規式。
// u 旗標讓 {1,100} 以字元（code point）計，與後端以 rune 計一致
export const MENTION_RE = /\[([^[\]\n]{1,100})\]\(food:([0-9a-f-]{36})\)/gu

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/

export type Segment = { text: string } | { text: string; foodId: string }

// 把訊息拆成一般文字與引用片段；UUID 形狀不符的標記照一般文字
export function parseMentions(s: string): Segment[] {
  const out: Segment[] = []
  let last = 0
  const push = (text: string) => {
    if (!text) return
    const prev = out[out.length - 1]
    if (prev && !('foodId' in prev)) prev.text += text
    else out.push({ text })
  }
  for (const m of s.matchAll(MENTION_RE)) {
    if (!UUID_RE.test(m[2])) continue
    push(s.slice(last, m.index))
    out.push({ text: m[1], foodId: m[2] })
    last = m.index + m[0].length
  }
  push(s.slice(last))
  return out
}

// 引用標記：顯示文字的半形方括號換成全形、換行換成空白、最多 100 字
export function serializeMention(display: string, foodId: string): string {
  const text = [...display.replace(/\[/g, '［').replace(/\]/g, '］').replace(/\r?\n/g, ' ')].slice(0, MAX_DISPLAY).join('')
  return `[${text}](food:${foodId})`
}

// 把標記換成顯示文字的純文字（摘要、標題等不顯示標記的地方）
export function plainText(s: string): string {
  return parseMentions(s)
    .map((seg) => seg.text)
    .join('')
}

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
