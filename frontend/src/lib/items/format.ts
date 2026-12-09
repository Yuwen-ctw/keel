import type { Account, CatalogList } from '../catalog'
import type { DiffLine, FieldSpec, ItemCtx, ItemDef } from './types'

export const LOADING_TEXT = '…'
export const FAILED_TEXT = '（無法讀取）'

// 目錄資料的名稱文字：載入中為「…」、載入失敗為「（無法讀取）」，載入後才呼叫 text 取名稱（不顯示 UUID）
export function nameText(list: CatalogList | Account[] | 'failed' | null, text: () => string): string {
  if (list === 'failed') return FAILED_TEXT
  if (!list) return LOADING_TEXT
  return text()
}

// 兩個版本的差異行：只列指定鍵中文字不同者；amountKey 由右側數值呈現，不列
export function diffLines<T>(def: ItemDef<T>, before: T, after: T, keys: string[], ctx: ItemCtx): DiffLine[] {
  const out: DiffLine[] = []
  for (const key of keys) {
    if (key === def.amountKey) continue
    const f = def.fields.find((x) => x.key === key)
    if (!f) continue
    const from = f.text(before, ctx)
    const to = f.text(after, ctx)
    if (from !== to) out.push({ label: f.label, from, to })
  }
  return out
}

// 一個欄位在兩個值之間的文字是否不同（欄位區的原值標示與彈窗的未儲存判斷共用）。
// 名稱還在讀取或讀取失敗時（「…」「（無法讀取）」）兩邊文字可能相同，改以 rawDiffers 判斷值本身是否不同
export function fieldTextDiffers<T>(spec: FieldSpec<T>, a: T, b: T, ctx: ItemCtx, rawDiffers: () => boolean): boolean {
  const ta = spec.text(a, ctx)
  const tb = spec.text(b, ctx)
  if (ta !== tb) return true
  const placeholder = ta.includes(LOADING_TEXT) || ta.includes(FAILED_TEXT)
  return placeholder && rawDiffers()
}
