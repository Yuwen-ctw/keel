import { api } from './api'

// discardAttachment 刪除未送出的附件（使用者按 ✕ 或上傳期間切換對話）。
// 失敗不提示、不阻擋操作：每日排程會清除殘留的附件。
export function discardAttachment(id: string): void {
  api('DELETE', `/v1/attachments/${id}`).catch(() => {})
}
