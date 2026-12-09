// 回報啟動進度給啟動看門狗（public/boot.js）；看門狗不存在（測試、未經 index.html 載入）時不做任何事。
export type BootStage = 'auth-config' | 'auth-restore' | 'route'

declare global {
  interface Window {
    keelBoot?: { mark(stage: BootStage): void; done(): void }
  }
}

export function markBoot(stage: BootStage): void {
  window.keelBoot?.mark(stage)
}

// 第一次導覽完成（或已交給修復畫面）時呼叫，看門狗停止計時並移除畫面
export function bootDone(): void {
  window.keelBoot?.done()
}
