// 長條圖 Y 軸的刻度：0、一半、上限

// 上限：以最大值位數單位的一半為步長往上取整（1,280 → 1,500）；
// 結果不是大於等於 2 的偶數整數時再往上取到偶數，讓一半的刻度也是整數（7 → 8）。
// 最大值小於等於 0 時為 0（只畫 0 線）。
export function niceMax(max: number): number {
  if (!(max > 0)) return 0
  const unit = 10 ** Math.floor(Math.log10(max)) / 2
  // 去掉浮點誤差再取整，避免 1500 / 500 算成 3.0000000001 而多進一格
  let top = Math.ceil(Math.round((max / unit) * 1e9) / 1e9) * unit
  if (top < 2 || !Number.isInteger(top) || top % 2 !== 0) top = Math.max(2, Math.ceil(top / 2) * 2)
  return top
}

// 刻度文字：一萬以上以「萬」縮寫、最多一位小數；一萬以下為千分位整數
export function axisLabel(v: number): string {
  if (v >= 10000) return `${Math.round(v / 1000) / 10}萬`
  return Math.round(v).toLocaleString('en-US')
}
