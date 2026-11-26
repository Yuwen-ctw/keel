// 動態載入的頁面檔案（JS／CSS）載入失敗時的處理：
// 第一次整頁載入目標網址；已重載過仍失敗則顯示修復畫面；修復後仍失敗視為程式問題，顯示錯誤畫面。
// 離線時不重載也不修復（修復會清掉離線可用的快取），只顯示離線畫面。
import { ref } from 'vue'
import type { Router } from 'vue-router'

const KEY_RELOADED = 'keel.chunkReloaded'
const KEY_REPAIRED = 'keel.chunkRepaired'

export interface RecoveryState {
  stage: 'repair' | 'error' | 'offline'
  url: string
  file: string
  at: string
}

export const recoveryState = ref<RecoveryState | null>(null)

type Deps = { win?: Window }

const CHUNK_ERROR = [
  'Failed to fetch dynamically imported module',
  'error loading dynamically imported module',
  'Importing a module script failed',
  'Unable to preload CSS',
]

export function isChunkLoadError(err: unknown): boolean {
  const msg = err instanceof Error ? err.message : String(err ?? '')
  return CHUNK_ERROR.some((s) => msg.includes(s))
}

function failedFile(err: unknown): string {
  const msg = err instanceof Error ? err.message : String(err ?? '')
  return msg.match(/\/assets\/[^\s'")]+/)?.[0] ?? ''
}

function storage(win: Window): Storage | null {
  try {
    return win.sessionStorage
  } catch {
    return null
  }
}

function trySet(s: Storage, key: string, value: string): boolean {
  try {
    s.setItem(key, value)
    return true
  } catch {
    return false
  }
}

export function handleChunkError(err: unknown, targetUrl: string, deps: Deps = {}): void {
  if (!isChunkLoadError(err)) return
  const win = deps.win ?? window
  const base = { url: targetUrl, file: failedFile(err), at: new Date().toISOString() }
  if (win.navigator.onLine === false) {
    recoveryState.value = { stage: 'offline', ...base }
    return
  }
  const s = storage(win)
  // 記號寫不進去時（封鎖網站資料、空間不足）不自動重載，否則每次失敗都會再重載而停不下來。
  if (s && !s.getItem(KEY_RELOADED) && trySet(s, KEY_RELOADED, targetUrl)) {
    win.location.assign(targetUrl)
    return
  }
  recoveryState.value = { stage: s?.getItem(KEY_REPAIRED) ? 'error' : 'repair', ...base }
}

// repairAndReload 註銷這個網站的 service worker、刪除所有 Cache Storage，再載入失敗的網址。
export async function repairAndReload(deps: Deps = {}): Promise<void> {
  const win = deps.win ?? window
  const url = recoveryState.value?.url ?? win.location.href
  try {
    const regs = (await win.navigator.serviceWorker?.getRegistrations()) ?? []
    await Promise.all(regs.map((r) => r.unregister()))
  } catch {
    // 無法註銷時照樣重新載入
  }
  try {
    const keys = (await win.caches?.keys()) ?? []
    await Promise.all(keys.map((k) => win.caches.delete(k)))
  } catch {
    // 無法刪除快取時照樣重新載入
  }
  const s = storage(win)
  if (s) trySet(s, KEY_REPAIRED, '1')
  if (s) trySet(s, KEY_RELOADED, url)
  win.location.assign(url)
}

// retry 保留記號直接重新載入：已修復過仍失敗會直接回到錯誤畫面，不再繞回自動重載與修復畫面；
// 換頁成功時記號會由 markNavigationOk 清除。
export function retry(deps: Deps = {}): void {
  const win = deps.win ?? window
  win.location.assign(recoveryState.value?.url ?? win.location.href)
}

// markNavigationOk 在換頁成功後清除記號，之後再遇到失敗時可再自動重載一次。
export function markNavigationOk(deps: Deps = {}): void {
  const s = storage(deps.win ?? window)
  s?.removeItem(KEY_RELOADED)
  s?.removeItem(KEY_REPAIRED)
}

// installChunkRecovery 讓路由頁面載入失敗時走兜底流程，換頁成功時清除記號。
export function installChunkRecovery(router: Router, deps: Deps & { origin?: string } = {}): void {
  const origin = deps.origin ?? window.location.origin
  router.onError((err, to) => {
    handleChunkError(err, new URL(to.fullPath, origin).href, deps)
  })
  router.afterEach((_to, _from, failure) => {
    if (!failure) markNavigationOk(deps)
  })
}
