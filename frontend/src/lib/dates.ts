const taipeiFormat = new Intl.DateTimeFormat('en-CA', {
  timeZone: 'Asia/Taipei',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
})

// 台北時區的今天，格式 YYYY-MM-DD
export function todayTaipei(): string {
  return taipeiFormat.format(new Date())
}

// "2026-11-19"（或 RFC 3339 時間）→ "11/19"
export function formatDate(s: string): string {
  const m = /^\d{4}-(\d{2})-(\d{2})/.exec(s)
  return m ? `${m[1]}/${m[2]}` : s
}

// 今年（offset 0：1/1 到今天）或去年（offset -1：整年）的起訖
export function yearRange(today: string, offset: 0 | -1): { from: string; to: string } {
  const y = Number(today.slice(0, 4)) + offset
  return { from: `${y}-01-01`, to: offset === 0 ? today : `${y}-12-31` }
}

// 近 12 個月（含本月）：從 11 個月前的 1 日到今天
export function last12Months(today: string): { from: string; to: string } {
  let y = Number(today.slice(0, 4))
  let m = Number(today.slice(5, 7)) - 11
  if (m < 1) {
    m += 12
    y -= 1
  }
  return { from: `${y}-${String(m).padStart(2, '0')}-01`, to: today }
}
