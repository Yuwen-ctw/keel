import { computed, ref, watch } from 'vue'
import { currentUser } from './auth'

// 對話輸入草稿：每個對話各自保存未送出的文字與已上傳的附件，存在 localStorage，一位使用者一個鍵。
// 後端會刪除建立超過 24 小時、未被訊息引用的附件，所以草稿也以 24 小時為限：
// 整筆依最後修改時間、附件依各自加入時間判斷。所有存取失敗都視為沒有草稿，不打擾使用者。

export const DRAFT_TTL_MS = 24 * 60 * 60 * 1000

export interface ComposerDraft {
  text: string
  attachments: { id: string; addedAt: number }[]
  updatedAt: number
}

type Store = Record<string, ComposerDraft>

const keyOf = (uid: string) => `keel:composer:${uid}`

function read(uid: string): Store {
  try {
    const raw = localStorage.getItem(keyOf(uid))
    if (!raw) return {}
    const v = JSON.parse(raw) as unknown
    return v && typeof v === 'object' && !Array.isArray(v) ? (v as Store) : {}
  } catch {
    return {}
  }
}

function write(uid: string, store: Store): void {
  try {
    if (Object.keys(store).length === 0) localStorage.removeItem(keyOf(uid))
    else localStorage.setItem(keyOf(uid), JSON.stringify(store))
  } catch {
    // 無法寫入（私密模式、空間不足）時放棄保存
  }
}

const isEmpty = (d: ComposerDraft) => d.text === '' && d.attachments.length === 0

// 套用過期規則；回傳是否有變動
function prune(store: Store, now: number): boolean {
  let changed = false
  for (const [id, d] of Object.entries(store)) {
    if (!d || typeof d.updatedAt !== 'number' || now - d.updatedAt > DRAFT_TTL_MS) {
      delete store[id]
      changed = true
      continue
    }
    const atts = (d.attachments ?? []).filter((a) => now - a.addedAt <= DRAFT_TTL_MS)
    if (atts.length !== (d.attachments ?? []).length) {
      d.attachments = atts
      changed = true
    }
    if (isEmpty({ ...d, text: d.text ?? '' })) {
      delete store[id]
      changed = true
    }
  }
  return changed
}

function update(uid: string, convId: string, fn: (d: ComposerDraft) => void): void {
  const store = read(uid)
  const now = Date.now()
  prune(store, now)
  const d = store[convId] ?? { text: '', attachments: [], updatedAt: now }
  fn(d)
  d.updatedAt = now
  if (isEmpty(d)) delete store[convId]
  else store[convId] = d
  write(uid, store)
}

/** 讀取對話的草稿（已套用過期規則並寫回）；沒有時回傳 null。 */
export function loadDraft(uid: string, convId: string): ComposerDraft | null {
  const store = read(uid)
  if (prune(store, Date.now())) write(uid, store)
  const d = store[convId]
  return d ? { text: d.text, attachments: [...d.attachments], updatedAt: d.updatedAt } : null
}

export function saveText(uid: string, convId: string, text: string): void {
  update(uid, convId, (d) => {
    d.text = text
  })
}

export function addDraftAttachment(uid: string, convId: string, id: string): void {
  update(uid, convId, (d) => {
    if (!d.attachments.some((a) => a.id === id)) d.attachments.push({ id, addedAt: Date.now() })
  })
}

export function removeDraftAttachment(uid: string, convId: string, id: string): void {
  update(uid, convId, (d) => {
    d.attachments = d.attachments.filter((a) => a.id !== id)
  })
}

export function clearDraft(uid: string, convId: string): void {
  const store = read(uid)
  if (!(convId in store)) return
  delete store[convId]
  write(uid, store)
}

/** 清掃整個鍵的過期項目。 */
export function sweepDrafts(uid: string): void {
  const store = read(uid)
  if (prune(store, Date.now())) write(uid, store)
}

/** 刪除使用者的所有草稿。 */
export function clearAllDrafts(uid: string): void {
  try {
    localStorage.removeItem(keyOf(uid))
  } catch {
    // 無法存取時略過
  }
}

// 附件上傳中的數量；上傳不隨 ChatView 卸載中止，新版接管要等它結束
const uploads = ref(0)
export const uploadingAny = computed(() => uploads.value > 0)
export function beginUpload(): void {
  uploads.value++
}
export function endUpload(): void {
  uploads.value = Math.max(0, uploads.value - 1)
}

/**
 * 登入狀態改變時處理草稿：登入（含重新整理後恢復登入）時清掃過期項目；
 * 登出或換人登入時刪除上一位使用者的草稿，共用裝置不留下前一位的輸入。
 */
export function initComposerDrafts(): void {
  watch(
    () => currentUser.value?.uid,
    (now, prev) => {
      if (prev && prev !== now) clearAllDrafts(prev)
      if (now) sweepDrafts(now)
    },
    { immediate: true },
  )
}
