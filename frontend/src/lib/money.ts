// 金額一律以後端字串處理，只做字串運算，不用 Number 加總。

const MINUS = '−'

interface Parts {
  negative: boolean
  int: string
  frac: string
}

function parse(s: string): Parts {
  const m = /^\s*([+-])?(\d*)(?:\.(\d*))?\s*$/.exec(s)
  if (!m || (m[2] === '' && !m[3])) {
    return { negative: false, int: '0', frac: '' }
  }
  const int = m[2].replace(/^0+(?=\d)/, '') || '0'
  const frac = (m[3] ?? '').replace(/0+$/, '')
  const isZero = /^0+$/.test(int) && frac === ''
  return { negative: m[1] === '-' && !isZero, int, frac }
}

function group(int: string): string {
  return int.replace(/\B(?=(\d{3})+(?!\d))/g, ',')
}

export function formatMoney(
  s: string,
  opts: { sign?: boolean; currency?: 'TWD' | 'USD' } = {},
): string {
  const { negative, int, frac } = parse(s)
  const isZero = int === '0' && frac === ''
  const prefix = opts.currency === 'USD' ? 'US$' : 'NT$'
  const sign = negative ? MINUS : opts.sign && !isZero ? '+' : ''
  return `${sign}${prefix}${group(int)}${frac ? '.' + frac : ''}`
}

// 金額字串是否為 0（"0"、"0.00"、"-0" 皆是）；不經過浮點數
export function isZeroMoney(s: string): boolean {
  const { int, frac } = parse(s)
  return int === '0' && frac === ''
}

// "0.1692" → "16.92%"：把小數點右移兩位，不經過浮點數
export function formatPercent(s: string | null): string {
  if (s === null) return '—'
  const { negative, int, frac } = parse(s)
  const padded = (frac + '00').slice(0, Math.max(frac.length, 2))
  const shifted = int === '0' ? padded.slice(0, 2) : int + padded.slice(0, 2)
  const outInt = shifted.replace(/^0+(?=\d)/, '') || '0'
  const outFrac = padded.slice(2).replace(/0+$/, '')
  const isZero = outInt === '0' && outFrac === ''
  return `${negative && !isZero ? MINUS : ''}${outInt}${outFrac ? '.' + outFrac : ''}%`
}
