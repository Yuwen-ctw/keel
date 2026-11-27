import { api, ApiError } from './api'
import { todayTaipei } from './dates'

export type AmendmentKind = 'amendment' | 'meal_amendment'

// 上一次的確認其實已成功（回應遺失），之後又改了內容：新的內容沒有送出，畫面應重新載入讓使用者看到已生效的值
export class AmendmentAlreadyApplied extends Error {
  constructor() {
    super('上一次的修改已生效，請重新開啟這筆紀錄再修改')
    this.name = 'AmendmentAlreadyApplied'
  }
}

// 修改已入帳的紀錄：建立修改提案草稿並立即確認。確認失敗時保留草稿，
// 重試時沿用（內容不同就先更新），不會產生多個；放棄時捨棄保留的草稿。
// 儲存途中放棄：還沒送出確認就不再確認並捨棄草稿；確認已送出則等結果，成功照常生效、失敗才捨棄。
export function useAmendmentCommit() {
  // tried：這個草稿已送出過確認（回應可能遺失）
  let pending: { id: string; key: string; tried: boolean } | null = null
  let inFlight = false
  let abandoned = false

  async function discardPending(): Promise<void> {
    if (!pending) return
    const id = pending.id
    pending = null
    await api('POST', `/v1/events/${id}/discard`)
  }

  // 確認；上一次確認的回應遺失（其實已成功）時，重試會回 conflict，此時事件已確認就視為成功。
  // 第一次確認的 conflict 是一般錯誤（例如目標已被作廢），不另外查詢。
  async function confirm(p: { id: string; tried: boolean }): Promise<void> {
    const id = p.id
    const retry = p.tried
    p.tried = true
    try {
      await api('POST', `/v1/events/${id}/confirm`)
    } catch (e) {
      if (!retry || !(e instanceof ApiError && e.code === 'conflict')) throw e
      const ev = await api<{ status: string }>('GET', `/v1/events/${id}`).catch(() => null)
      if (ev?.status !== 'confirmed') throw e
    }
  }

  // 更新保留的草稿；上一次確認其實已成功（回應遺失）時會回 conflict：清掉草稿，請使用者以新的內容重新開始
  async function update(p: { id: string; tried: boolean }, body: unknown): Promise<void> {
    try {
      await api('PUT', `/v1/events/${p.id}`, body)
    } catch (e) {
      if (!p.tried || !(e instanceof ApiError && e.code === 'conflict')) throw e
      const ev = await api<{ status: string }>('GET', `/v1/events/${p.id}`).catch(() => null)
      if (ev?.status !== 'confirmed') throw e
      pending = null
      throw new AmendmentAlreadyApplied()
    }
  }

  async function commit(kind: AmendmentKind, payload: unknown): Promise<void> {
    const key = JSON.stringify([kind, payload])
    const body = { kind, occurred_on: todayTaipei(), note: '', payload }
    inFlight = true
    abandoned = false
    try {
      if (!pending) {
        const created = await api<{ id: string }>('POST', '/v1/events', body)
        pending = { id: created.id, key, tried: false }
      } else if (pending.key !== key) {
        await update(pending, body)
        pending.key = key
        pending.tried = false // 新內容還沒送出確認
      }
      if (abandoned) {
        await discardPending()
        throw new Error('已取消')
      }
      await confirm(pending)
      pending = null
    } catch (e) {
      if (abandoned) await discardPending().catch(() => {})
      throw e
    } finally {
      inFlight = false
    }
  }

  async function abandon(): Promise<void> {
    if (inFlight) {
      abandoned = true
      return
    }
    await discardPending()
  }

  return { commit, abandon }
}
