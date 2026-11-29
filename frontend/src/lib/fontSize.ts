import { ref } from 'vue'

// 字體大小存在這台裝置：設定 html 的 --font-base，全 App 以 rem 隨之縮放
export type FontSize = 'sm' | 'md' | 'lg'

export const FONT_SIZES: { key: FontSize; label: string; px: number }[] = [
  { key: 'sm', label: '小', px: 16 },
  { key: 'md', label: '標準', px: 18 },
  { key: 'lg', label: '大', px: 20 },
]

const KEY = 'keel.fontSize'

function load(): FontSize {
  try {
    const v = localStorage.getItem(KEY)
    return FONT_SIZES.some((s) => s.key === v) ? (v as FontSize) : 'md'
  } catch {
    return 'md'
  }
}

export const fontSize = ref<FontSize>(load())

export function applyFontSize(): void {
  const px = FONT_SIZES.find((s) => s.key === fontSize.value)!.px
  document.documentElement.style.setProperty('--font-base', `${px}px`)
}

export function setFontSize(v: FontSize): void {
  fontSize.value = v
  try {
    localStorage.setItem(KEY, v)
  } catch {
    // 無法存取 localStorage 時只保留記憶體狀態
  }
  applyFontSize()
}
