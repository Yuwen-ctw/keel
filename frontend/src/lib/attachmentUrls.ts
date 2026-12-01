import { ref, type Ref } from 'vue'
import { ApiError, apiBlob } from './api'

// 附件圖片的 blob: URL 共用快取：同一個附件只下載一次，依引用數管理，最後一個使用者釋放時才 revoke。
// 縮圖與大圖共用同一份，開大圖不再下載；送出訊息時預覽換成訊息縮圖也沿用同一份。

// failed：讀取失敗（任何原因）；missing：後端回 404，附件已被刪除或不存在
export type AttachmentEntry = { url: Ref<string | null>; failed: Ref<boolean>; missing: Ref<boolean> }

type Slot = AttachmentEntry & { refs: number }

const slots = new Map<string, Slot>()

/** 取得附件的網址並增加引用數；第一次取得時開始下載。 */
export function acquireAttachment(id: string): AttachmentEntry {
  const existing = slots.get(id)
  if (existing) {
    existing.refs++
    return existing
  }
  const slot: Slot = { url: ref(null), failed: ref(false), missing: ref(false), refs: 1 }
  slots.set(id, slot)
  apiBlob(`/v1/attachments/${id}`)
    .then((blob) => {
      const u = URL.createObjectURL(blob)
      // 下載期間已全部釋放（或已換成新的一份）：立刻釋放，不保留
      if (slots.get(id) !== slot) URL.revokeObjectURL(u)
      else slot.url.value = u
    })
    .catch((e) => {
      // 下載或建立網址失敗；離線、5xx 等暫時性錯誤不算不存在
      slot.failed.value = true
      if (e instanceof ApiError && e.status === 404) slot.missing.value = true
    })
  return slot
}

/** 減少引用數；歸零時釋放網址並移除登記。 */
export function releaseAttachment(id: string): void {
  const slot = slots.get(id)
  if (!slot) return
  slot.refs--
  if (slot.refs > 0) return
  slots.delete(id)
  if (slot.url.value) URL.revokeObjectURL(slot.url.value)
}

/** 附件目前是否載入失敗；沒有登記時為 false。 */
export function attachmentFailed(id: string): boolean {
  return slots.get(id)?.failed.value ?? false
}
