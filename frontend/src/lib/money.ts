// 金額一律以後端字串處理，只做字串運算，不用 Number 加總。

export const MINUS = '−'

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

export function group(int: string): string {
  return int.replace(/\B(?=(\d{3})+(?!\d))/g, ',')
}

// 十進位字串 → [整數值, 小數位數]；格式不符（含空字串、科學記號）回傳 null
export function parseDecimal(s: string): [bigint, number] | null {
  const m = /^(-?)(\d*)(?:\.(\d*))?$/.exec(s.trim())
  if (!m || (m[2] === '' && !m[3])) return null
  const frac = m[3] ?? ''
  const v = BigInt((m[2] || '0') + frac)
  return [m[1] === '-' ? -v : v, frac.length]
}

// 兩個十進位字串精確相乘（BigInt）；任一格式不符回傳 null
export function mulDecimals(a: string, b: string): string | null {
  const x = parseDecimal(a)
  const y = parseDecimal(b)
  if (!x || !y) return null
  const scale = x[1] + y[1]
  const total = x[0] * y[0]
  const neg = total < 0n
  const digits = (neg ? -total : total).toString().padStart(scale + 1, '0')
  const int = digits.slice(0, digits.length - scale)
  const frac = digits.slice(digits.length - scale)
  return `${neg ? '-' : ''}${int}${frac ? '.' + frac : ''}`
}

export type Currency = 'TWD' | 'USD'

// 台幣顯示為整數（四捨五入，half away from zero），不帶 NT$ 前綴；USD 加 US$ 並顯示到分
export function formatMoney(
  s: string,
  opts: { sign?: boolean; currency?: Currency } = {},
): string {
  const { negative, int, frac } = parse(s)
  const usd = opts.currency === 'USD'
  let rounded: string
  let cents = ''
  if (usd) {
    // 美元到分：四捨五入到 2 位（half away from zero），.00 省略
    const total = BigInt(int + (frac + '00').slice(0, 2)) + ((frac[2] ?? '0') >= '5' ? 1n : 0n)
    rounded = (total / 100n).toString()
    const c = (total % 100n).toString().padStart(2, '0')
    cents = c === '00' ? '' : '.' + c
  } else {
    rounded = frac !== '' && frac[0] >= '5' ? (BigInt(int) + 1n).toString() : int
  }
  const isZero = rounded === '0' && cents === ''
  const prefix = usd ? 'US$' : ''
  const sign = isZero ? '' : negative ? MINUS : opts.sign ? '+' : ''
  return `${sign}${prefix}${group(rounded)}${cents}`
}

// 單價顯示：最多 4 位小數並去掉尾端 0；USD 加 US$
export function formatPrice(s: string, opts: { currency?: Currency } = {}): string {
  const { negative, int, frac } = parse(s)
  const f = frac.slice(0, 4).replace(/0+$/, '')
  const isZero = int === '0' && f === ''
  const prefix = opts.currency === 'USD' ? 'US$' : ''
  return `${negative && !isZero ? MINUS : ''}${prefix}${group(int)}${f ? '.' + f : ''}`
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

// 金額取負：不經過浮點數，0 維持 "0"
export function negateMoney(s: string): string {
  const { negative, int, frac } = parse(s)
  if (int === '0' && frac === '') return '0'
  return `${negative ? '' : '-'}${int}${frac ? '.' + frac : ''}`
}

// 正數補 + 號後交給 money 格式化（負數與 0 不補）
export function signedMoney(s: string, money: (amount: string) => string): string {
  const { negative } = parse(s)
  return (negative || isZeroMoney(s) ? '' : '+') + money(s)
}

// 以字串精確加總金額（BigInt，依最長的小數位數對齊），不經過浮點數；結果去掉尾端 0。
export function sumMoney(values: string[]): string {
  const parts = values.map(parse)
  const scale = Math.max(0, ...parts.map((p) => p.frac.length))
  let total = 0n
  for (const p of parts) {
    const v = BigInt(p.int + p.frac.padEnd(scale, '0'))
    total += p.negative ? -v : v
  }
  const neg = total < 0n
  const digits = (neg ? -total : total).toString().padStart(scale + 1, '0')
  const int = digits.slice(0, digits.length - scale)
  const frac = digits.slice(digits.length - scale).replace(/0+$/, '')
  return `${neg ? '-' : ''}${int}${frac ? '.' + frac : ''}`
}

// 各幣別顯示的小數位數；未列出的幣別為 2 位
const CURRENCY_DECIMALS: Record<string, number> = { TWD: 0, USD: 2 }

// 幣別代號加金額，依幣別小數位四捨五入（half away from zero）並補足小數位，例如「TWD 12,340」「USD 25.00」
export function formatCurrencyAmount(s: string, currency: string): string {
  const digits = CURRENCY_DECIMALS[currency] ?? 2
  const { negative, int, frac } = parse(s)
  const scaled = BigInt(int + frac.padEnd(digits, '0').slice(0, digits)) + ((frac[digits] ?? '0') >= '5' ? 1n : 0n)
  const text = scaled.toString().padStart(digits + 1, '0')
  const whole = text.slice(0, text.length - digits)
  const cents = digits > 0 ? '.' + text.slice(text.length - digits) : ''
  const sign = negative && scaled !== 0n ? MINUS : ''
  return `${currency} ${sign}${group(whole)}${cents}`
}
