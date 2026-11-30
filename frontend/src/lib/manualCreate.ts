import { readonly, ref, shallowRef, type Ref } from 'vue'
import { api, ApiError } from './api'
import type { EventDoc } from './events'

export interface ManualBody {
  kind: 'general' | 'meal'
  occurred_on: string
  note: string
  payload: unknown
}

// stale：較早送出的不同內容已儲存
export type ManualOutcome = 'created' | 'stale'
export const STALE_MESSAGE = '上一次的內容已儲存，請在紀錄上修改'

const ID_TAKEN = '這個 ID 已被使用'

// 表單錯誤：內容被拒絕（invalid），或 conflict 但不是 ID 已被使用；其餘（網路、5xx、429、ID 已被使用）不是
export function isFormError(e: unknown): e is ApiError {
  if (!(e instanceof ApiError)) return false
  return e.code === 'invalid' || (e.code === 'conflict' && e.message !== ID_TAKEN)
}

// 手動新增的送出：同一份表單重試時沿用同一個 ID，讓伺服器以 ID 辨識重送。
// onSaved：送出成功（created 或 stale）後呼叫，event 是伺服器實際儲存的紀錄（stale 時不等於送出的內容），與表單是否仍掛載無關，頁面藉此重新載入列表
export function useManualCreate<S>(opts?: { onSaved?: (outcome: ManualOutcome, snapshot: S, event: EventDoc) => void }) {
  let id = crypto.randomUUID()
  let sent: string[] = []
  const busy = ref(false)
  const restore = shallowRef<S | null>(null)

  function reset() {
    id = crypto.randomUUID()
    sent = []
    restore.value = null
  }

  async function submit(body: ManualBody, snapshot: S): Promise<ManualOutcome> {
    if (busy.value) throw new Error('儲存中')
    busy.value = true
    const content = JSON.stringify(body)
    if (!sent.includes(content)) sent.push(content)
    // 儲存中重新開啟表單要是空白：結果確定後 ID 會重設，不能再帶著已送出的內容
    restore.value = null
    try {
      const res = await api<{ created: boolean; event: EventDoc }>('POST', '/v1/events/manual', { id, ...body })
      const stale = !res.created && sent.some((s) => s !== content)
      reset()
      const outcome: ManualOutcome = stale ? 'stale' : 'created'
      opts?.onSaved?.(outcome, snapshot, res.event)
      return outcome
    } catch (e) {
      if (e instanceof ApiError && e.code === 'conflict' && e.message === ID_TAKEN) {
        reset()
      } else if (isFormError(e)) {
        // 只移除被拒絕的內容，先前不確定是否已儲存的內容仍保留
        sent = sent.filter((s) => s !== content)
        // 先前仍有不確定的內容時，這個 ID 的結果還沒確定，保留還原內容
        restore.value = sent.length > 0 ? snapshot : null
      } else {
        restore.value = snapshot
      }
      throw e
    } finally {
      busy.value = false
    }
  }

  return { submit, busy: readonly(busy), restore: restore as Readonly<Ref<S | null>> }
}
