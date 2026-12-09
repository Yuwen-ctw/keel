import { computed, type WritableComputedRef } from 'vue'
import { FAILED_TEXT, LOADING_TEXT } from '../../lib/items/format'
import type { ItemCtx, ItemDef } from '../../lib/items/types'

// 受控欄位區的共用工具：每次輸入都以新物件送出，不保存自己的狀態
export function useFieldModel<T extends object>(props: { modelValue: T }, emit: (v: T) => void) {
  function set(patch: Partial<T>) {
    emit({ ...props.modelValue, ...patch })
  }
  // 與 v-model 搭配的可寫計算值；read／write 可轉換顯示值與存入值
  function bind<K extends keyof T, V = T[K]>(
    key: K,
    read: (raw: T[K]) => V = (raw) => raw as unknown as V,
    write: (val: V) => T[K] = (val) => val as unknown as T[K],
  ): WritableComputedRef<V> {
    return computed({
      get: () => read(props.modelValue[key]),
      set: (val) => set({ [key]: write(val) } as unknown as Partial<T>),
    })
  }
  return { set, bind }
}

// ItemField 的原值標示
export interface OriginalMark {
  text: string
  changed: boolean
}

// 欄位與原值的比對（所有欄位區共用）：以項目定義中該鍵的 FieldSpec.text 比較「還原後」與目前的文字。
// 「還原後」= 目前值套上還原內容（patch，預設為把該鍵設回 original[key]），所以只比較這一個欄位造成的差異。
// view 把欄位區的值轉成定義使用的形狀（例如飲食表單值 → 飲食紀錄）
export function useOriginal<T extends object, V = T>(opts: {
  value: () => T
  original: () => Partial<T> | undefined
  set: (patch: Partial<T>) => void
  def: () => Pick<ItemDef<V>, 'fields'>
  ctx: () => ItemCtx
  view?: (x: T) => V
}) {
  const view = opts.view ?? ((x: T) => x as unknown as V)

  // 預設的還原內容：該鍵在 original 中才有
  function patchOf(key: keyof T & string): Partial<T> | undefined {
    const o = opts.original()
    return o && key in o ? ({ [key]: o[key] } as Partial<T>) : undefined
  }

  // 巢狀欄位的還原內容：只把路徑末端設回原值，其餘沿用目前值
  // （例如 patchAt('nutrients', 'protein') 只還原蛋白質、patchAt('food', 'name') 只還原食品名稱）。路徑末端不在原值中時為 undefined
  function patchAt(...path: string[]): Partial<T> | undefined {
    let o: unknown = opts.original()
    for (const k of path) {
      if (!o || typeof o !== 'object' || !(k in o)) return undefined
      o = (o as Record<string, unknown>)[k]
    }
    const put = (cur: unknown, [k, ...rest]: string[]): unknown => ({
      ...(cur as object),
      [k]: rest.length ? put((cur as Record<string, unknown> | undefined)?.[k], rest) : o,
    })
    const next = put(opts.value(), path) as Record<string, unknown>
    return { [path[0]]: next[path[0]] } as Partial<T>
  }

  // specKey：定義中的欄位鍵；patch：按「還原」時套用的內容。沒有原值或定義沒有這個欄位時不標示。
  // 名稱還在讀取或讀取失敗時（「…」「（無法讀取）」）兩邊文字可能相同，改以值本身判斷是否不同
  function mark(specKey: string, patch: Partial<T> | undefined = patchOf(specKey as keyof T & string)): OriginalMark | undefined {
    const spec = opts.def().fields.find((f) => f.key === specKey)
    if (!spec || !patch) return undefined
    const ctx = opts.ctx()
    const value = opts.value()
    const text = spec.text(view({ ...value, ...patch }), ctx)
    const placeholder = text.includes(LOADING_TEXT) || text.includes(FAILED_TEXT)
    const rawDiffers = () =>
      Object.keys(patch).some((k) => JSON.stringify(patch[k as keyof T]) !== JSON.stringify(value[k as keyof T]))
    return { text, changed: text !== spec.text(view(value), ctx) || (placeholder && rawDiffers()) }
  }

  function restore(specKey: string, patch: Partial<T> | undefined = patchOf(specKey as keyof T & string)) {
    if (patch) opts.set(patch)
  }

  return { mark, restore, patchOf, patchAt }
}
