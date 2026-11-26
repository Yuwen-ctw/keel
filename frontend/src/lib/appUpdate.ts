// 新版前端的接管時機：新 service worker 裝好後先等待（舊 SW 與舊快取保留，開著的頁面照常運作），
// 只在安全時機接管並整頁載入——換頁時，或分頁回到可見且使用者沒有輸入到一半時。
import type { RegisterSWOptions } from 'vite-plugin-pwa/types'

type Register = (options: RegisterSWOptions) => (reloadPage?: boolean) => Promise<void>

const CHECK_INTERVAL_MS = 60 * 60 * 1000
// 新 SW 沒有在這段時間內接管時，仍直接載入目標網址（伺服器上就是新版）。
const TAKEOVER_TIMEOUT_MS = 3000

let pending = false
let composerDirty = false
let updateSW: ((reloadPage?: boolean) => Promise<void>) | null = null
let targetUrl = ''
let navigated = false
let win: Window = window

function go() {
  if (navigated) return
  navigated = true
  win.location.assign(targetUrl)
}

export function initAppUpdate(deps: { register: Register; win?: Window; intervalMs?: number }): void {
  win = deps.win ?? window
  const intervalMs = deps.intervalMs ?? CHECK_INTERVAL_MS
  let registration: ServiceWorkerRegistration | undefined
  const check = () => {
    void registration?.update().catch(() => {})
  }
  updateSW = deps.register({
    onNeedRefresh() {
      pending = true
    },
    // 新 SW 接管後由我們決定載入哪個網址（套件預設會重新載入目前頁面）。
    onNeedReload() {
      go()
    },
    onRegisteredSW(_url, reg) {
      registration = reg
      win.setInterval(check, intervalMs)
    },
  })
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible') return
    check()
    if (pending && !isTyping()) void applyUpdate(win.location.href)
  })
}

export function hasPendingUpdate(): boolean {
  return pending
}

// applyUpdate 讓等待中的新 SW 接管，接管後整頁載入 url。
export async function applyUpdate(url: string): Promise<void> {
  targetUrl = url
  navigated = false
  win.setTimeout(go, TAKEOVER_TIMEOUT_MS)
  try {
    await updateSW?.()
  } catch {
    go()
  }
}

export function setComposerDirty(dirty: boolean): void {
  composerDirty = dirty
}

// isTyping：焦點在可輸入的元素上，或聊天輸入框有未送出的文字。
export function isTyping(): boolean {
  if (composerDirty) return true
  const el = document.activeElement
  if (!(el instanceof HTMLElement)) return false
  return el.matches('input, textarea, select') || el.isContentEditable === true
}
