import { inject, provide, type InjectionKey } from 'vue'

// 本次報表頁造訪中已遇過的查詢鍵：快取命中時只有第一次遇到才背景更新。
// 由 ReportsView 提供，子元件因切換檢視重建時仍共用同一份；離開報表頁即丟棄。
const KEY: InjectionKey<Set<string>> = Symbol('reportVisit')

export function provideReportVisit(): void {
  provide(KEY, new Set<string>())
}

// 沒有提供者時（元件單獨使用）以元件自己的記錄代替
export function useReportVisit(): { firstSeen(key: string): boolean } {
  const seen = inject(KEY, () => new Set<string>(), true)
  return {
    firstSeen(key: string): boolean {
      if (seen.has(key)) return false
      seen.add(key)
      return true
    },
  }
}
