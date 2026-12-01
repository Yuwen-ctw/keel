// 紀錄列表的查詢範圍：範圍內列表只到今天，今天以後的紀錄改以預排列查詢
export interface RangePlan {
  // 範圍內列表；只查預排時兩者皆無
  from?: string
  to?: string
  upcoming?: 'true' | 'only'
  upcomingFrom?: string
  upcomingTo?: string
}

// openEnded：本月、近三個月、今年、全部，預排不設上限；其他期間依結束日決定是否帶預排
export function planRange(r: { from: string; to: string }, today: string, openEnded: boolean): RangePlan {
  if (openEnded) return { ...(r.from ? { from: r.from } : {}), to: today, upcoming: 'true' }
  // 結束日在今天以前：照原範圍，不帶預排
  if (r.to && r.to < today) return { ...(r.from ? { from: r.from } : {}), to: r.to }
  // 以下結束日未填（不設上限）或在今天以後；預排上限只在有結束日時帶
  const upTo = r.to ? { upcomingTo: r.to } : {}
  // 整段在未來：只查預排
  if (r.from && r.from > today) return { upcoming: 'only', upcomingFrom: r.from, ...upTo }
  // 跨過今天：範圍截到今天，預排到結束日
  return { ...(r.from ? { from: r.from } : {}), to: today, upcoming: 'true', ...upTo }
}

// 轉成後端的查詢參數，空值不出現
export function rangeParams(p: RangePlan): Record<string, string> {
  const out: Record<string, string> = {}
  const set = (k: string, v: string | undefined) => {
    if (v) out[k] = v
  }
  set('from', p.from)
  set('to', p.to)
  set('upcoming', p.upcoming)
  set('upcoming_from', p.upcomingFrom)
  set('upcoming_to', p.upcomingTo)
  return out
}
