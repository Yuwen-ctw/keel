import { api } from './api'

// 建置時由 vite.config.ts 的 define 寫入（來源為 KEEL_COMMIT、KEEL_BUILT_AT 環境變數）；本機開發為空字串。
declare const __APP_COMMIT__: string
declare const __APP_BUILT_AT__: string

/** 版本顯示文字：2026.11.28（7b1ef63）；只有 commit 時只顯示 commit；都沒有時為「開發版」。 */
export function formatVersion(commit: string, builtAt: string): string {
  if (!commit && !builtAt) return '開發版'
  if (!builtAt) return commit
  const date = builtAt.replaceAll('-', '.')
  return commit ? `${date}（${commit}）` : date
}

/** 目前這個畫面的版本。 */
export function currentVersion(): string {
  return formatVersion(__APP_COMMIT__, __APP_BUILT_AT__)
}

/** 伺服器的版本；讀取失敗時為「無法取得」。 */
export async function fetchLatestVersion(): Promise<string> {
  try {
    const v = await api<{ commit: string; built_at: string }>('GET', '/v1/version')
    return formatVersion(v.commit ?? '', v.built_at ?? '')
  } catch {
    return '無法取得'
  }
}
