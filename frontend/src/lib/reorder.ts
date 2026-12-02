// 把 ids 中 from 位置的項目移到 to 位置，回傳新陣列
export function moveId(ids: string[], from: number, to: number): string[] {
  const out = [...ids]
  const [x] = out.splice(from, 1)
  out.splice(to, 0, x)
  return out
}
