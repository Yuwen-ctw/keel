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

// 日期加減天數（UTC 運算，避免時區位移）
export function addDays(d: string, n: number): string {
  const t = new Date(`${d}T00:00:00Z`)
  t.setUTCDate(t.getUTCDate() + n)
  return t.toISOString().slice(0, 10)
}

// n 個月前的同一天；該月沒有這天就退到月底（3/31 的一個月前是 2/28）
export function monthsAgo(d: string, n: number): string {
  const total = Number(d.slice(0, 4)) * 12 + Number(d.slice(5, 7)) - 1 - n
  const y = Math.floor(total / 12)
  const m = total % 12
  const last = new Date(Date.UTC(y, m + 1, 0)).getUTCDate()
  const day = Math.min(Number(d.slice(8, 10)), last)
  return `${y}-${String(m + 1).padStart(2, '0')}-${String(day).padStart(2, '0')}`
}

// 同 formatDate，但不是今年的日期補上年份："2025-12-30" → "2025/12/30"；今年維持 "11/19"
export function formatDateY(s: string, today: string = todayTaipei()): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(s)
  if (!m) return s
  return m[1] === today.slice(0, 4) ? `${m[2]}/${m[3]}` : `${m[1]}/${m[2]}/${m[3]}`
}

const taipeiTimeFormat = new Intl.DateTimeFormat('en-GB', {
  timeZone: 'Asia/Taipei',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})

// RFC 3339 時間 → 台北時區的 "YYYY-MM-DDTHH:mm"（datetime-local 的值）
export function toTaipeiLocal(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const p = Object.fromEntries(taipeiTimeFormat.formatToParts(d).map((x) => [x.type, x.value]))
  return `${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}`
}

// RFC 3339 時間 → 台北時區的 "HH:MM"
export function timeTaipei(iso: string): string {
  return toTaipeiLocal(iso).slice(11)
}

// datetime-local 的值（視為台北時間）→ RFC 3339（+08:00）
export function fromTaipeiLocal(s: string): string {
  return `${s}:00+08:00`
}
