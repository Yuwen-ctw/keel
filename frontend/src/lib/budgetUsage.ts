// 金額字串轉成 1/10000 的整數單位（後端金額最多 4 位小數），避免浮點運算；格式不符時丟出錯誤而不是當成 0
function units(s: string): bigint {
  const m = /^([+-])?(\d+)(?:\.(\d{1,4}))?$/.exec(s.trim())
  if (!m) throw new Error(`budgetUsage: 無法解析金額 ${JSON.stringify(s)}`)
  const v = BigInt(m[2] + (m[3] ?? '').padEnd(4, '0'))
  return m[1] === '-' ? -v : v
}

// 整數除法往負無限大取整（BigInt 的 / 是往 0 截斷）
function floorDiv(a: bigint, b: bigint): bigint {
  const q = a / b
  return (a % b !== 0n && (a < 0n) !== (b < 0n)) ? q - 1n : q
}

export interface BudgetUsage {
  pct: number | null
  width: number
  over: boolean
}

// 已用比例 = 期間支出 ÷（期間支出 + 目前餘額）；分母即期初餘額加期間撥入
export function budgetUsage(out: string, balance: string): BudgetUsage {
  const o = units(out)
  const d = o + units(balance)
  if (d > 0n) {
    // 四捨五入（0.5 進位）：floor((o × 100 + d / 2) ÷ d) = floor((2 × o × 100 + d) ÷ 2d)
    const pct = Number(floorDiv(2n * o * 100n + d, 2n * d))
    return { pct, width: Math.max(0, Math.min(pct, 100)), over: pct > 100 }
  }
  // 期初就已超支：無法計算比例，進度條滿格
  if (o > 0n) return { pct: null, width: 100, over: true }
  return { pct: 0, width: 0, over: false }
}
