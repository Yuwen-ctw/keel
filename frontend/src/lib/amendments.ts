import { api } from './api'
import { todayTaipei } from './dates'

export type AmendmentKind = 'amendment' | 'meal_amendment'

// 修改已入帳的紀錄：建立修改提案草稿並立即確認。確認失敗時保留草稿，
// 重試時沿用（內容不同就先更新），不會產生多個；放棄時捨棄保留的草稿。
export function useAmendmentCommit() {
  let pending: { id: string; key: string } | null = null

  async function commit(kind: AmendmentKind, payload: unknown): Promise<void> {
    const key = JSON.stringify([kind, payload])
    const body = { kind, occurred_on: todayTaipei(), note: '', payload }
    if (!pending) {
      const created = await api<{ id: string }>('POST', '/v1/events', body)
      pending = { id: created.id, key }
    } else if (pending.key !== key) {
      await api('PUT', `/v1/events/${pending.id}`, body)
      pending.key = key
    }
    await api('POST', `/v1/events/${pending.id}/confirm`)
    pending = null
  }

  async function abandon(): Promise<void> {
    if (!pending) return
    const id = pending.id
    pending = null
    await api('POST', `/v1/events/${id}/discard`)
  }

  return { commit, abandon }
}
