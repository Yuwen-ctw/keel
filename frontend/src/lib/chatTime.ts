// 對話訊息的日期分隔線與時間，一律以台北時區判斷。

const dayFormat = new Intl.DateTimeFormat('en-CA', {
  timeZone: 'Asia/Taipei',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
})

const timeFormat = new Intl.DateTimeFormat('en-GB', {
  timeZone: 'Asia/Taipei',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})

const weekdays = ['日', '一', '二', '三', '四', '五', '六']

// RFC 3339 時間 → 台北的日期 YYYY-MM-DD
export function taipeiDay(iso: string): string {
  return dayFormat.format(new Date(iso))
}

// 日曆日 YYYY-MM-DD 加減天數（以 UTC 計算，不受本機時區影響）
function shiftDay(day: string, delta: number): string {
  const d = new Date(`${day}T00:00:00Z`)
  d.setUTCDate(d.getUTCDate() + delta)
  return d.toISOString().slice(0, 10)
}

// 日期分隔線標籤：今天、昨天、11/24（一）；不是今年時為 2025/12/31（三）
export function dayLabel(iso: string, today: string): string {
  const day = taipeiDay(iso)
  if (day === today) return '今天'
  if (day === shiftDay(today, -1)) return '昨天'
  const [y, m, d] = day.split('-')
  const week = weekdays[new Date(`${day}T00:00:00Z`).getUTCDay()]
  const md = `${m}/${d}`.replace(/^0/, '').replace(/\/0/, '/')
  return y === today.slice(0, 4) ? `${md}（${week}）` : `${y}/${md}（${week}）`
}

// 訊息時間：24 小時制 HH:mm（台北時間）
export function timeLabel(iso: string): string {
  return timeFormat.format(new Date(iso))
}

// 對話資訊卡的建立時間：本年 11/26 09:12；不是今年時 2025/11/26 09:12（台北時間）
export function infoTimeLabel(iso: string, today: string): string {
  const [y, m, d] = taipeiDay(iso).split('-')
  const hm = timeLabel(iso)
  return y === today.slice(0, 4) ? `${m}/${d} ${hm}` : `${y}/${m}/${d} ${hm}`
}
