// 回報啟動進度給啟動看門狗（src/bootWatchdog.js，建置時內嵌進 index.html）；看門狗不存在（測試、未經 index.html 載入）時不做任何事。
export type BootStage = 'auth-config' | 'auth-restore' | 'route'

declare global {
  interface Window {
    keelBoot?: { mark(stage: BootStage): void; done(): void; fail(message: string): void }
  }
}

export function markBoot(stage: BootStage): void {
  window.keelBoot?.mark(stage)
}

// 第一次導覽完成（或已交給修復畫面）時呼叫，看門狗停止計時並移除畫面
export function bootDone(): void {
  window.keelBoot?.done()
}

// 啟動時主程式已知的錯誤：看門狗立即顯示，不等逾時
export function bootFail(message: string): void {
  window.keelBoot?.fail(message)
}
