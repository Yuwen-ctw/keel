import { MINUS, formatMoney, formatPercent, group, isZeroMoney, type Currency } from './money'

// 正負號以字串判斷，0 與 null 不上色
export function signClass(s: string | null): '' | 'pos' | 'neg' {
  if (s === null || isZeroMoney(s)) return ''
  return /^\s*-/.test(s) ? 'neg' : 'pos'
}

export function signedRate(s: string | null): string {
  if (s === null) return '—'
  const text = formatPercent(s)
  return signClass(s) === 'pos' && text !== '0%' ? `+${text}` : text
}

export function signedAmount(s: string | null, currency: Currency): string {
  return s === null ? '—' : formatMoney(s, { currency, sign: true })
}

// 股數：整數部分加千分位，小數去掉尾端 0
export function formatQuantity(s: string): string {
  const m = /^\s*(-)?(\d*)(?:\.(\d*))?\s*$/.exec(s)
  if (!m) return s
  const int = (m[2] || '0').replace(/^0+(?=\d)/, '')
  const frac = (m[3] ?? '').replace(/0+$/, '')
  const zero = int === '0' && frac === ''
  return `${m[1] && !zero ? MINUS : ''}${group(int)}${frac ? '.' + frac : ''}`
}
