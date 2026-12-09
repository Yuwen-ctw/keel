// 輸入法的按鍵：組字中，或 Safari／WebKit 在 compositionend 之後才送出的確認鍵（isComposing 為 false、keyCode 為 229）。
// 這些按鍵屬於輸入法，元件不應拿來選取、送出或換行
export function isImeKeyEvent(e: KeyboardEvent): boolean {
  return e.isComposing || e.keyCode === 229
}
