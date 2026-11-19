import { nextTick } from 'vue'

// 測試用：以欄位標籤找輸入元件（Sheet 傳送到 body，所以從 document 找）
function labelOf(text: string): HTMLLabelElement {
  const l = [...document.body.querySelectorAll('label')].find((x) => x.querySelector('.lbl')?.textContent?.trim() === text)
  if (!l) throw new Error(`找不到欄位：${text}`)
  return l
}
export function field<T extends HTMLElement = HTMLInputElement>(text: string): T {
  return labelOf(text).querySelector('input,select,textarea') as T
}
export function fieldError(text: string): string {
  return labelOf(text).parentElement?.querySelector('.err')?.textContent?.trim() ?? ''
}
export async function setVal(el: HTMLElement, v: string): Promise<void> {
  const e = el as HTMLInputElement
  e.value = v
  e.dispatchEvent(new Event(el instanceof HTMLSelectElement ? 'change' : 'input'))
  await nextTick()
}
export function btn(text: string, root: ParentNode = document.body): HTMLButtonElement {
  const b = [...root.querySelectorAll('button')].find((x) => x.textContent?.trim() === text)
  if (!b) throw new Error(`找不到按鈕：${text}`)
  return b
}
export function hasBtn(text: string, root: ParentNode = document.body): boolean {
  return [...root.querySelectorAll('button')].some((x) => x.textContent?.trim() === text)
}
