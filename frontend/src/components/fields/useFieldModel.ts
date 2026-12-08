import { computed, type WritableComputedRef } from 'vue'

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
