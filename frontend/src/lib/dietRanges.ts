import { addDays, monthsAgo } from './dates'

export type DietRange = '3d' | '1w' | '2w' | '1m' | '3m' | '6m' | '1y'

export const DIET_RANGES: { key: DietRange; label: string }[] = [
  { key: '3d', label: '3天' },
  { key: '1w', label: '1週' },
  { key: '2w', label: '2週' },
  { key: '1m', label: '1月' },
  { key: '3m', label: '3月' },
  { key: '6m', label: '半年' },
  { key: '1y', label: '1年' },
]

export function rangeFor(
  r: DietRange,
  today: string,
): { from: string; to: string; period: 'day' | 'week' | 'month' } {
  switch (r) {
    case '3d': return { from: addDays(today, -2), to: today, period: 'day' }
    case '1w': return { from: addDays(today, -6), to: today, period: 'day' }
    case '2w': return { from: addDays(today, -13), to: today, period: 'day' }
    case '1m': return { from: addDays(today, -29), to: today, period: 'day' }
    case '3m': return { from: addDays(monthsAgo(today, 3), 1), to: today, period: 'week' }
    case '6m': return { from: addDays(monthsAgo(today, 6), 1), to: today, period: 'month' }
    case '1y': return { from: addDays(monthsAgo(today, 12), 1), to: today, period: 'month' }
  }
}
