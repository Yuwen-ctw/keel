import { ref, watch } from 'vue'

export type ModuleTab = 'finance' | 'diet'
const KEY = 'keel.moduleTab'

function load(): ModuleTab {
  try {
    return localStorage.getItem(KEY) === 'diet' ? 'diet' : 'finance'
  } catch {
    return 'finance'
  }
}

export const moduleTab = ref<ModuleTab>(load())

watch(
  moduleTab,
  (v) => {
    try {
      localStorage.setItem(KEY, v)
    } catch {
      // 無法存取 localStorage 時只保留記憶體狀態
    }
  },
  { flush: 'sync' },
)
