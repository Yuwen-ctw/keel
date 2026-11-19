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
