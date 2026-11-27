// 報表的期間與月曆計算；日期一律為 YYYY-MM-DD、月份為 YYYY-MM，只做字串與 UTC 運算，不受執行環境時區影響。

const pad = (n: number) => String(n).padStart(2, '0')

function daysInMonth(month: string): number {
  return new Date(Date.UTC(Number(month.slice(0, 4)), Number(month.slice(5, 7)), 0)).getUTCDate()
}

// 月份加減 n 個月
export function shiftMonth(month: string, n: number): string {
  const total = Number(month.slice(0, 4)) * 12 + Number(month.slice(5, 7)) - 1 + n
  return `${Math.floor(total / 12)}-${pad((total % 12) + 1)}`
}

export function monthRange(month: string): { from: string; to: string } {
  return { from: `${month}-01`, to: `${month}-${pad(daysInMonth(month))}` }
}

export function yearRangeOf(year: number): { from: string; to: string } {
  return { from: `${year}-01-01`, to: `${year}-12-31` }
}

// 月表格的期間欄：最新在前；過去年度 12 個月、今年只到本月、未來年度沒有
export function monthColumns(year: number, today: string): string[] {
  const thisYear = Number(today.slice(0, 4))
  if (year > thisYear) return []
  const last = year === thisYear ? Number(today.slice(5, 7)) : 12
  const out: string[] = []
  for (let m = last; m >= 1; m--) out.push(`${year}-${pad(m)}`)
  return out
}

// 該月的日期（舊到新）；本月只到今天、未來月份沒有
export function monthDays(month: string, today: string): string[] {
  const cur = today.slice(0, 7)
  if (month > cur) return []
  const last = month === cur ? Number(today.slice(8, 10)) : daysInMonth(month)
  const out: string[] = []
  for (let d = 1; d <= last; d++) out.push(`${month}-${pad(d)}`)
  return out
}

// 日均的分母：過去月份為當月天數，本月為到今天為止的天數
export function averageDays(month: string, today: string): number {
  return month === today.slice(0, 7) ? Number(today.slice(8, 10)) : daysInMonth(month)
}

// 月曆格子：週日開頭，1 日之前補 null，長度補到 7 的倍數
export function calendarCells(month: string): (string | null)[] {
  const first = new Date(`${month}-01T00:00:00Z`).getUTCDay()
  const out: (string | null)[] = Array(first).fill(null)
  for (let d = 1; d <= daysInMonth(month); d++) out.push(`${month}-${pad(d)}`)
  while (out.length % 7 !== 0) out.push(null)
  return out
}

// 月曆熱度：非正數或沒有最大值為 0，其餘依占當月最高的比例分四級
export function heatLevel(value: number, max: number): 0 | 1 | 2 | 3 | 4 {
  if (value <= 0 || max <= 0) return 0
  return Math.min(4, Math.ceil((4 * value) / max)) as 1 | 2 | 3 | 4
}

// 期間的結束日截到今天：今年、本月的數字只算到今天，與看得到的欄位一致
export function clampToToday(r: { from: string; to: string }, today: string): { from: string; to: string } {
  return { from: r.from, to: r.to > today ? today : r.to }
}
