// 新版前端的接管時機：新 service worker 裝好後先等待（舊 SW 與舊快取保留，開著的頁面照常運作），
// 只在安全時機接管並整頁載入——換頁時，或分頁回到可見且頁面上沒有未完成的輸入時。
import type { RegisterSWOptions } from 'vite-plugin-pwa/types'

type Register = (options: RegisterSWOptions) => (reloadPage?: boolean) => Promise<void>

const CHECK_INTERVAL_MS = 60 * 60 * 1000
// 新 SW 沒有在這段時間內接管時，仍直接載入目標網址（伺服器上就是新版）。
const TAKEOVER_TIMEOUT_MS = 3000

let pending = false
let composerDirty = false
let updateSW: ((reloadPage?: boolean) => Promise<void>) | null = null
let registration: ServiceWorkerRegistration | undefined
// applying 只在本分頁呼叫 applyUpdate 後為 true；其他分頁啟用新版造成的接管不導向本分頁。
let applying = false
let targetUrl = ''
let replaceEntry = false
// popNav：最近一次換頁由上一頁／下一頁（popstate）觸發。
let popNav = false
let navigated = false
let win: Window = window

function go() {
  if (navigated) return
  navigated = true
  if (replaceEntry) win.location.replace(targetUrl)
  else win.location.assign(targetUrl)
}

// initAppUpdate 註冊 service worker 並開始監聽；回傳的函式解除所有監聽與定期檢查。
export function initAppUpdate(deps: { register: Register; win?: Window; intervalMs?: number }): () => void {
  win = deps.win ?? window
  const intervalMs = deps.intervalMs ?? CHECK_INTERVAL_MS
  const check = () => {
    void registration?.update().catch(() => {})
  }
  let interval: ReturnType<typeof setInterval> | undefined
  let disposed = false
  updateSW = deps.register({
    onNeedRefresh() {
      pending = true
    },
    // 新 SW 接管後由我們決定載入哪個網址（套件預設會重新載入目前頁面）。
    // 別的分頁套用新版也會觸發這裡；此時本分頁只保留「待套用」，等下次換頁或回到分頁。
    onNeedReload() {
      if (applying) go()
      else pending = true
    },
    onRegisteredSW(_url, reg) {
      registration = reg
      if (!disposed) interval = win.setInterval(check, intervalMs)
    },
  })
  const onPop = () => {
    popNav = true
  }
  const onVisible = () => {
    if (document.visibilityState !== 'visible') return
    check()
    if (pending && !isTyping()) void applyUpdate(win.location.href, { replace: true })
  }
  win.addEventListener('popstate', onPop)
  document.addEventListener('visibilitychange', onVisible)
  return () => {
    disposed = true
    if (interval !== undefined) win.clearInterval(interval)
    win.removeEventListener('popstate', onPop)
    document.removeEventListener('visibilitychange', onVisible)
  }
}

// takePopNavigation 回傳最近一次換頁是否由上一頁／下一頁觸發，並清除記號（每次換頁取用一次）。
export function takePopNavigation(): boolean {
  const p = popNav
  popNav = false
  return p
}

export function hasPendingUpdate(): boolean {
  return pending
}

// applyUpdate 讓等待中的新 SW 接管，接管後整頁載入 url。
// 沒有等待中的 SW（已被其他分頁啟用，或本頁不受 SW 控制）時直接載入，伺服器上就是新版。
// replace 為 true 時取代目前的瀏覽紀錄（用於上一頁／下一頁換頁完成後原地換版）。
export async function applyUpdate(url: string, opts: { replace?: boolean } = {}): Promise<void> {
  targetUrl = url
  replaceEntry = opts.replace === true
  navigated = false
  applying = true
  if (!registration?.waiting) {
    go()
    return
  }
  win.setTimeout(go, TAKEOVER_TIMEOUT_MS)
  try {
    await updateSW?.()
  } catch {
    go()
  }
}

// setComposerDirty：聊天輸入框有未送出的文字，或正在送出、上傳、等待回覆。
export function setComposerDirty(dirty: boolean): void {
  composerDirty = dirty
}

function fieldChanged(el: Element): boolean {
  if (el instanceof HTMLInputElement) {
    if (el.type === 'checkbox' || el.type === 'radio') return el.checked !== el.defaultChecked
    if (['button', 'submit', 'reset', 'hidden', 'file'].includes(el.type)) return false
    return el.value !== el.defaultValue
  }
  if (el instanceof HTMLTextAreaElement) return el.value !== el.defaultValue
  if (el instanceof HTMLSelectElement) return [...el.options].some((o) => o.selected !== o.defaultSelected)
  return false
}

// isTyping：頁面上有未完成的輸入——聊天忙碌、焦點在可輸入元素、有開著的對話框，
// 或任何欄位的值與初始值不同。寧可多判定為輸入中（改在下次換頁套用新版），也不讓使用者的內容遺失。
export function isTyping(): boolean {
  if (composerDirty) return true
  const el = document.activeElement
  if (el instanceof HTMLElement && (el.matches('input, textarea, select') || el.isContentEditable === true)) return true
  if (document.querySelector('[role="dialog"], [role="alertdialog"], dialog[open]')) return true
  return [...document.querySelectorAll('input, textarea, select')].some(fieldChanged)
}
