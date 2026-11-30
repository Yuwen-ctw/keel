// 草稿逐項修改面板的共用邏輯：開關、項次、儲存（PUT 整份 payload）與錯誤歸屬
import { ref, watch, type Ref } from 'vue'
import { api, ApiError } from './api'
import { refreshDraftSummary } from './draftSummary'
import { showError } from './notice'

export interface RoutedItemError {
  field?: string
  message: string
}

// 依錯誤欄位（`<prefix>[j].欄位`）判斷屬於哪一項：本項取出欄位名，其他項加上項次與描述。
// removed 為真表示錯誤來自移除請求：後端的 [j] 指送出的、少一項的陣列，
// j >= index 換回原本的 j + 1，且一律是其他項的錯誤（被移除的項目已不在送出內容）
export function routeItemError(
  e: ApiError,
  prefix: string,
  index: number,
  removed: boolean,
  describe: (j: number) => string | null,
): RoutedItemError {
  // 前綴可能含正規表示式的特殊字元，先跳脫
  const escaped = prefix.replace(/[.*+?^$()|[\]\\{}]/g, '\\$&')
  const re = new RegExp('^' + escaped + '\\[(\\d+)\\](?:\\.(.+))?$')
  const m = re.exec(e.field ?? '')
  if (!m) return { message: e.message }
  let j = Number(m[1])
  if (removed && j >= index) j++
  if (removed || j !== index) {
    const d = describe(j)
    return { message: d ? `第 ${j + 1} 項（${d}）：${e.message}` : `第 ${j + 1} 項：${e.message}` }
  }
  if (!m[2]) return { message: e.message }
  return { field: m[2], message: e.message }
}

interface PanelEvent {
  kind: string
  status: string
  occurred_on: string
  note: string
  source?: unknown
  payload?: unknown
}

export interface ItemPanelOptions {
  eventId: () => string
  ev: Ref<PanelEvent | null>
  items: () => unknown[]
  load: () => Promise<boolean>
  onChanged: (status: string) => void
}

export function useItemPanel(opts: ItemPanelOptions) {
  const open = ref(false)
  const index = ref(0)
  // 每次開啟以新的 key 重新掛載編輯器
  const key = ref(0)
  const saving = ref(false)
  const error = ref<ApiError | null>(null)
  // error 來自移除這一項的請求
  const removed = ref(false)
  // 開啟面板時的項目；重新讀取後內容不同（例如 AI 取代了草稿）就關閉面板，不以舊的項次儲存
  let snapshot = ''
  const itemsJson = () => JSON.stringify(opts.items())

  // 儲存中不可關閉面板（✕、背景、Esc），避免錯誤遺失或改開其他項
  function setOpen(v: boolean) {
    if (!saving.value) open.value = v
  }

  function openAt(i: number) {
    if (saving.value) return
    index.value = i
    error.value = null
    removed.value = false
    snapshot = itemsJson()
    key.value++
    open.value = true
  }

  watch(
    () => opts.items(),
    () => {
      if (open.value && itemsJson() !== snapshot) open.value = false
    },
  )

  // PUT 整份 payload；事件其他欄位沿用目前的內容
  async function put(payload: Record<string, unknown>, isRemoval: boolean): Promise<void> {
    const cur = opts.ev.value
    if (!cur || saving.value) return
    // 草稿內容已與開啟時不同：關閉面板，不覆蓋新內容
    if (itemsJson() !== snapshot) {
      open.value = false
      return
    }
    saving.value = true
    error.value = null
    removed.value = isRemoval
    try {
      await api('PUT', `/v1/events/${opts.eventId()}`, {
        kind: cur.kind,
        occurred_on: cur.occurred_on,
        note: cur.note,
        source: cur.source,
        payload,
      })
      open.value = false
      await opts.load()
      await refreshDraftSummary()
      opts.onChanged(opts.ev.value?.status ?? 'draft')
    } catch (e) {
      if (e instanceof ApiError && e.code === 'conflict') {
        // 草稿可能已在別處確認或捨棄：重新讀取，已非草稿就關閉面板
        await opts.load()
        if (opts.ev.value && opts.ev.value.status !== 'draft') {
          open.value = false
          await refreshDraftSummary()
          opts.onChanged(opts.ev.value.status)
        } else {
          error.value = e
        }
      } else if (e instanceof ApiError) {
        error.value = e
      } else {
        showError(e)
      }
    } finally {
      saving.value = false
    }
  }

  return { open, index, key, saving, error, removed, setOpen, openAt, put }
}
