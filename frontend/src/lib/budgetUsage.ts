import { sumMoney } from './money'

// 金額字串轉成 1/10000 的整數單位（後端金額最多 4 位小數），避免浮點相加
function units(s: string): bigint {
  const m = /^\s*([+-])?(\d*)(?:\.(\d*))?\s*$/.exec(s)
  if (!m) return 0n
  const v = BigInt((m[2] || '0') + (m[3] ?? '').slice(0, 4).padEnd(4, '0'))
  return m[1] === '-' ? -v : v
}

export interface BudgetUsage {
  pct: number | null
  width: number
  over: boolean
}

// 已用比例 = 期間支出 ÷（期間支出 + 目前餘額）；分母即期初餘額加期間撥入
export function budgetUsage(out: string, balance: string): BudgetUsage {
  const o = units(out)
  const d = units(sumMoney([out, balance]))
  if (d > 0n) {
    const pct = Math.round((Number(o) * 100) / Number(d))
    return { pct, width: Math.max(0, Math.min(pct, 100)), over: pct > 100 }
  }
  // 期初就已超支：無法計算比例，進度條滿格
  if (o > 0n) return { pct: null, width: 100, over: true }
  return { pct: 0, width: 0, over: false }
}
