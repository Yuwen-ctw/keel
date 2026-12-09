<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import Icon from '../components/Icon.vue'
import AttachmentImg from '../components/AttachmentImg.vue'
import ConversationInfo from '../components/ConversationInfo.vue'
import DraftCard from '../components/DraftCard.vue'
import RichText from '../components/RichText.vue'
import ConfirmDeleteSheet from '../components/ConfirmDeleteSheet.vue'
import ComposerMenu from '../components/ComposerMenu.vue'
import ModelPicker from '../components/ModelPicker.vue'
import UsagePopover from '../components/UsagePopover.vue'
import PhotoViewer from '../components/PhotoViewer.vue'
import { ApiError, api, upload } from '../lib/api'
import { discardAttachment } from '../lib/attachments'
import { attachmentFailed } from '../lib/attachmentUrls'
import { dayLabel, taipeiDay, timeLabel } from '../lib/chatTime'
import { compressImage } from '../lib/compressImage'
import { todayTaipei } from '../lib/dates'
import { lastOccurrence } from '../lib/chatCards'
import { parseMentions } from '../lib/mention'
import type { Conversation, ConversationStats, Message, ModelList } from '../lib/chatTypes'
import { refreshDraftSummary } from '../lib/draftSummary'
import { showError, showNotice } from '../lib/notice'
import type { ChatEvent } from '../lib/sse'
import { currentUser } from '../lib/auth'
import { replyState, startReply, subscribeReply } from '../lib/chatReplies'
import {
  addDraftAttachment,
  beginUpload,
  clearDraft,
  endUpload,
  loadDraft,
  onDraftAttachmentAdded,
  removeDraftAttachment,
  saveText,
  uploadingFor,
} from '../lib/composerDrafts'
import ConversationList from './ConversationList.vue'

const MAX_ATTACHMENTS = 5
const PAGE_SIZE = 30

const route = useRoute()
const router = useRouter()

const convId = computed(() => (route.params.id as string | undefined) || '')
const title = ref('新對話')
const messages = ref<Message[]>([]) // 由舊到新
// 同一事件（草稿被取代時沿用 id）只在最後一則引用它的訊息顯示卡片
const cardOwner = computed(() => lastOccurrence(messages.value))
const visibleIds = computed(() => {
  const out = new Map<string, string[]>()
  for (const m of messages.value) out.set(m.id, (m.event_ids ?? []).filter((id) => cardOwner.value.get(id) === m.id))
  return out
})
const next = ref('')
const loadingOlder = ref(false)
const input = ref('')
const attachments = ref<{ id: string }[]>([])
const uid = computed(() => currentUser.value?.uid ?? '')
// 回覆狀態在元件外依對話保存：換頁、換對話不中止串流（見 lib/chatReplies）
const reply = computed(() => replyState(convId.value))
const sending = computed(() => reply.value.sending)
const streamingText = computed(() => reply.value.streamingText)
const errorEventIds = computed(() => reply.value.errorEventIds)
const sendError = ref('') // 串流開始前的錯誤（驗證、每日上限）；訊息未送出
const errorText = computed(() => sendError.value || reply.value.errorText)
// 上傳中狀態依對話記在元件外；上傳不隨換對話或卸載中止，完成後附件進開始上傳時的對話草稿
const uploading = computed(() => uploadingFor(convId.value))
const listOpen = ref(false)
const scroller = ref<HTMLElement | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const infoBtn = ref<HTMLButtonElement | null>(null)
const modelOpen = ref(false)
const models = ref<ModelList>({ items: [], default: '' })
const convModel = ref('') // 後端保存的對話模型；可能已不在清單內
const conversation = ref<Conversation | null>(null) // 資訊卡用的對話內容（建立時間）
const stats = ref<ConversationStats | null>(null)
const infoOpen = ref(false)
const confirmOpen = ref(false)
const deleting = ref(false)

let titleTimer: ReturnType<typeof setTimeout> | null = null
let pinned = true // 使用者是否貼近底部；是才自動捲到底

const canSend = computed(
  () => !sending.value && !uploading.value && (input.value.trim() !== '' || attachments.value.length > 0),
)
// 對話模型已移出清單：選單顯示預設模型，並提示下次回覆會改用它
const modelRemoved = computed(
  () => models.value.items.length > 0 && convModel.value !== '' && !models.value.items.includes(convModel.value),
)
const selectedModel = computed(() => (modelRemoved.value ? models.value.default : convModel.value))
const modelNotice = computed(() =>
  modelRemoved.value ? `原模型 ${convModel.value} 已停用，接下來會使用 ${models.value.default}` : '',
)

// 日期分隔線：第一則或與前一則不同天（台北時區）時顯示
const today = computed(() => {
  void messages.value.length // 新訊息進來時重新取今天，跨午夜後標籤會更新
  return todayTaipei()
})
function newDay(i: number): boolean {
  const cur = messages.value[i]
  const prev = messages.value[i - 1]
  return !prev || taipeiDay(prev.created_at) !== taipeiDay(cur.created_at)
}

// 用量浮出框：可 hover 的裝置（電腦）移入時顯示；其他裝置點擊切換，點其他地方關閉。同時只開一個。
const openUsageId = ref<string | null>(null)
const canHover = typeof window.matchMedia === 'function' && window.matchMedia('(hover: hover) and (pointer: fine)').matches
function onAiClick(m: Message, e: MouseEvent) {
  if (canHover) return
  if (!m.usage) {
    openUsageId.value = null // 點了沒有用量的回覆：關掉其他回覆的浮出框
    return
  }
  if ((e.target as Element | null)?.closest('a, button')) return
  if (window.getSelection()?.toString()) return // 拖曳選取文字
  openUsageId.value = openUsageId.value === m.id ? null : m.id
}
function onAiHover(m: Message, inside: boolean) {
  if (!canHover || !m.usage) return
  openUsageId.value = inside ? m.id : null
}
function onDocPointerDown(e: Event) {
  if (openUsageId.value && !(e.target as Element | null)?.closest('.usage-anchor')) openUsageId.value = null
}
// 對話資訊卡：點卡片與 ⓘ 以外的地方關閉
function onInfoPointerDown(e: Event) {
  if (infoOpen.value && !(e.target as Element | null)?.closest('.info-anchor')) infoOpen.value = false
}
document.addEventListener('pointerdown', onDocPointerDown)
document.addEventListener('pointerdown', onInfoPointerDown)
onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onDocPointerDown)
  document.removeEventListener('pointerdown', onInfoPointerDown)
})

// 照片大圖：group 為訊息 id，等待送出的預覽為 PENDING。
// 開啟時推一筆瀏覽紀錄（沿用 vue-router 的 state、網址不變），按返回只關閉大圖；
// 在頁面內關閉（大圖本身、送出、移除預覽）時，若仍停在開啟時推的那筆紀錄（識別碼與網址都相同）就退掉它，
// 避免之後按返回多停一次。換對話與卸載只清狀態：vue-router 的 replace 會把目前的 state 合併進新紀錄，
// 單看 photoViewer 旗標可能把已換到別頁的紀錄退掉。
const PENDING = 'pending'
const viewer = ref<{ group: string; ids: string[]; index: number } | null>(null)
let viewerEntry: { token: string; href: string } | null = null

function openViewer(group: string, ids: string[], index: number, e?: Event) {
  if (index < 0 || attachmentFailed(ids[index])) return
  // Safari 點按鈕不會給焦點：先聚焦縮圖，關閉大圖後焦點才回得來
  ;(e?.currentTarget as HTMLElement | null)?.focus?.()
  viewer.value = { group, ids: [...ids], index }
  const token = `${Date.now()}-${Math.random()}`
  history.pushState({ ...history.state, photoViewer: token }, '')
  viewerEntry = { token, href: location.href }
}

function closeViewer(retreat = true) {
  if (!viewer.value) return
  viewer.value = null
  const entry = viewerEntry
  viewerEntry = null
  if (retreat && entry && history.state?.photoViewer === entry.token && location.href === entry.href) history.back()
}

function onViewerIndex(i: number | null) {
  if (!viewer.value) return
  if (i !== null) {
    viewer.value = { ...viewer.value, index: i }
    return
  }
  closeViewer()
}

// 按返回：紀錄已經退回，只清狀態
function onPopState() {
  viewer.value = null
  viewerEntry = null
}
window.addEventListener('popstate', onPopState)
onBeforeUnmount(() => {
  window.removeEventListener('popstate', onPopState)
  closeViewer(false)
})

// 預覽有任何變動（移除、送出後清空）時，關閉開著的預覽組
watch(attachments, () => {
  if (viewer.value?.group === PENDING) closeViewer()
})

function nearBottom(el: HTMLElement): boolean {
  return el.scrollHeight - el.scrollTop - el.clientHeight < 80
}

function scrollToBottom(force = false) {
  if (force) pinned = true
  if (viewer.value) return // 大圖開著時不捲動背景；pinned 仍記下，關閉後的下一次更新會捲到底
  if (!pinned) return
  void nextTick(() => {
    if (scroller.value) scroller.value.scrollTop = scroller.value.scrollHeight
  })
}

// 對話 API 路徑；ID 來自網址，一律編碼後才放進路徑
function convPath(id: string): string {
  return `/v1/conversations/${encodeURIComponent(id)}`
}

async function newConversation(): Promise<string | null> {
  try {
    const c = await api<Conversation>('POST', '/v1/conversations')
    return c.id
  } catch (e) {
    showError(e)
    return null
  }
}

async function startNew() {
  const id = await newConversation()
  if (id) void router.push(`/chat/${id}`)
}

// 沒有指定對話：接續最近一個，沒有就建立
async function ensureConversation() {
  try {
    const res = await api<{ items: Conversation[] }>('GET', '/v1/conversations')
    const id = res.items[0]?.id ?? (await newConversation())
    if (id && !convId.value) void router.replace(`/chat/${id}`)
  } catch (e) {
    showError(e)
  }
}

// 模型清單只在進入對話頁時取一次；失敗時選單維持空白，不影響聊天
async function loadModels() {
  try {
    const res = await api<ModelList>('GET', '/v1/models')
    models.value = { items: res.items ?? [], default: res.default ?? '' }
  } catch {
    // 取不到清單時不顯示選單
  }
}
void loadModels()

async function loadStats(id: string) {
  try {
    const u = await api<ConversationStats>('GET', `${convPath(id)}/stats`)
    if (id === convId.value) stats.value = u
  } catch {
    // 對話資訊讀取失敗不打擾使用者
  }
}

// 資訊卡開著時才需要即時的 stats
function refreshStatsIfOpen(id: string) {
  if (infoOpen.value) void loadStats(id)
}

function toggleInfo() {
  infoOpen.value = !infoOpen.value
  if (infoOpen.value && convId.value) {
    stats.value = null // 先清掉舊數字，讀取期間顯示「—」
    void loadStats(convId.value)
  }
}

// 資訊卡按 Escape 關閉，焦點回到 ⓘ
function closeInfo() {
  infoOpen.value = false
  infoBtn.value?.focus()
}

// 刪除後回到最近的對話，沒有就新建
async function goAfterDelete() {
  try {
    const res = await api<{ items: Conversation[] }>('GET', '/v1/conversations')
    const id = res.items[0]?.id ?? (await newConversation())
    if (id) void router.replace(`/chat/${id}`)
  } catch (e) {
    showError(e)
  }
}

async function confirmDelete() {
  const id = convId.value
  if (!id || deleting.value || sending.value) return // 回覆串流中不刪除
  deleting.value = true
  try {
    await api('DELETE', convPath(id))
    forgetPendingText(id)
    if (uid.value) clearDraft(uid.value, id)
    confirmOpen.value = false
    infoOpen.value = false
    await goAfterDelete()
  } catch (e) {
    confirmOpen.value = false
    showError(e) // 顯示後端訊息並留在原對話
  } finally {
    deleting.value = false
  }
}

// 從對話列表刪除：清掉它的輸入草稿；刪的是目前的對話時改到最近的對話
function onListDeleted(id: string) {
  forgetPendingText(id)
  if (uid.value) clearDraft(uid.value, id)
  if (id === convId.value) void goAfterDelete()
}

function askDelete() {
  infoOpen.value = false
  confirmOpen.value = true
}

// 回覆完成後立即重讀對話（後端可能已把停用的模型寫回）與資訊卡（開著時）的 stats
async function refreshAfterReply(id: string) {
  refreshStatsIfOpen(id)
  try {
    const conv = await api<Conversation>('GET', convPath(id))
    if (id === convId.value) convModel.value = conv.model ?? convModel.value
  } catch {
    // 讀取失敗時維持原狀
  }
}

async function changeModel(model: string) {
  const id = convId.value
  const prev = convModel.value
  convModel.value = model
  try {
    await api<Conversation>('PATCH', convPath(id), { model })
  } catch (e) {
    if (id === convId.value) convModel.value = prev
    showError(e)
  }
}

// 輸入草稿：畫面上的輸入屬於 shownFor 這個對話；文字變動 300ms 後寫入 localStorage，
// 換對話、卸載、pagehide 時立即寫入。只有和上次寫入不同才寫，避免開啟對話就刷新 24 小時期限。
let shownFor = ''
let savedText = ''
let saveTimer: ReturnType<typeof setTimeout> | null = null
function persistText() {
  if (saveTimer) clearTimeout(saveTimer)
  saveTimer = null
  if (!shownFor || !uid.value || input.value === savedText) return
  saveText(uid.value, shownFor, input.value)
  savedText = input.value
}
watch(input, () => {
  if (saveTimer) clearTimeout(saveTimer)
  saveTimer = setTimeout(persistText, 300)
})
window.addEventListener('pagehide', persistText)
onBeforeUnmount(() => {
  persistText()
  window.removeEventListener('pagehide', persistText)
})

function restoreDraft(id: string) {
  const d = uid.value ? loadDraft(uid.value, id) : null
  shownFor = id
  savedText = d?.text ?? ''
  input.value = savedText
  attachments.value = (d?.attachments ?? []).map((a) => ({ id: a.id }))
}

// 串流事件：只有正在看這個對話的畫面會收到（換頁回來的新畫面也是），狀態本身由 lib/chatReplies 保存
function onReplyEvent(e: ChatEvent) {
  const id = convId.value
  switch (e.type) {
    case 'user':
      upsert(e.message)
      // 訊息已送出：清空輸入（可能是送出後離開又回來的新畫面，還原了尚未清掉的草稿）
      if (shownFor === id) {
        savedText = ''
        input.value = ''
        attachments.value = []
      }
      scrollToBottom(true)
      return
    case 'done':
      upsert(e.message)
      refreshTitleLater(id)
      void refreshAfterReply(id)
      break
    case 'error':
      if (e.message) upsert(e.message)
      // 後端呼叫模型前已寫回對話模型，失敗前的呼叫也已計入用量
      void refreshAfterReply(id)
      break
  }
  scrollToBottom()
}

// 附件上傳完成（可能由先前的畫面開始）：正在顯示該對話時加到預覽
const offAttachmentAdded = onDraftAttachmentAdded((u, cid, aid) => {
  if (u !== uid.value || cid !== shownFor || cid !== convId.value) return
  if (!attachments.value.some((a) => a.id === aid)) attachments.value.push({ id: aid })
})
onBeforeUnmount(offAttachmentAdded)

// 刪除目前顯示的對話：放棄還沒寫入的輸入，避免換對話時寫回已刪除對話的草稿
function forgetPendingText(id: string) {
  if (id !== shownFor) return
  if (saveTimer) clearTimeout(saveTimer)
  saveTimer = null
  savedText = input.value
}
let unsubscribe: (() => void) | null = null
watch(
  convId,
  (id) => {
    unsubscribe?.()
    unsubscribe = id ? subscribeReply(id, onReplyEvent) : null
  },
  { immediate: true },
)
onBeforeUnmount(() => unsubscribe?.())

async function loadConversation(id: string) {
  persistText()
  if (titleTimer) clearTimeout(titleTimer)
  pinned = true
  messages.value = []
  next.value = ''
  sendError.value = ''
  restoreDraft(id)
  title.value = '新對話'
  convModel.value = ''
  conversation.value = null
  stats.value = null
  infoOpen.value = false
  closeViewer(false)
  // 切換對話時關掉確認框：避免確認後刪到新開的對話
  confirmOpen.value = false
  deleting.value = false
  try {
    const [conv, page] = await Promise.all([
      api<Conversation>('GET', convPath(id)),
      api<{ items: Message[]; next?: string }>('GET', `${convPath(id)}/messages?limit=${PAGE_SIZE}`),
    ])
    if (id !== convId.value) return
    conversation.value = conv
    title.value = conv.title || '新對話'
    convModel.value = conv.model ?? ''
    messages.value = [...page.items].reverse()
    // 讀取期間串流可能已送來訊息：合併回覆狀態中的訊息，避免被讀取結果覆蓋
    for (const m of replyState(id).messages) upsert(m)
    next.value = page.next ?? ''
    scrollToBottom(true)
  } catch (e) {
    if (id !== convId.value) return
    // 對話不存在或 ID 格式不正確（例如過期的連結）：改接續最近的對話
    if (e instanceof ApiError && (e.code === 'not_found' || (e.code === 'invalid' && e.field === 'id'))) {
      if (uid.value) clearDraft(uid.value, id)
      void router.replace('/chat')
      return
    }
    showError(e)
  }
}

// 後端在背景產生標題；done 之後稍待一下再讀一次
function refreshTitleLater(id: string) {
  if (titleTimer) clearTimeout(titleTimer)
  titleTimer = setTimeout(async () => {
    try {
      const conv = await api<Conversation>('GET', convPath(id))
      if (id === convId.value) {
        if (conv.title) title.value = conv.title
        // 標題在回覆後的背景呼叫模型，它的 token 要等這時才讀得到
        refreshStatsIfOpen(id)
      }
    } catch {
      // 標題更新失敗不打擾使用者
    }
  }, 2000)
}

async function loadOlder() {
  const id = convId.value
  if (!next.value || loadingOlder.value || !id) return
  loadingOlder.value = true
  const el = scroller.value
  const prevHeight = el?.scrollHeight ?? 0
  const prevTop = el?.scrollTop ?? 0
  try {
    const page = await api<{ items: Message[]; next?: string }>(
      'GET',
      `${convPath(id)}/messages?before=${encodeURIComponent(next.value)}&limit=${PAGE_SIZE}`,
    )
    if (id !== convId.value) return
    messages.value = [...[...page.items].reverse(), ...messages.value]
    next.value = page.next ?? ''
    await nextTick()
    if (el) el.scrollTop = prevTop + (el.scrollHeight - prevHeight) // 維持原本看的位置
  } catch (e) {
    showError(e)
  } finally {
    loadingOlder.value = false
  }
}

function onScroll() {
  const el = scroller.value
  if (!el) return
  pinned = nearBottom(el)
  if (el.scrollTop < 40) void loadOlder()
}

watch(
  convId,
  (id) => {
    if (id) void loadConversation(id)
    else void ensureConversation()
  },
  { immediate: true },
)
void refreshDraftSummary()

async function onFiles(ev: Event) {
  const el = ev.target as HTMLInputElement
  const files = Array.from(el.files ?? [])
  el.value = ''
  const room = MAX_ATTACHMENTS - attachments.value.length
  if (files.length > room) showNotice(`最多附 ${MAX_ATTACHMENTS} 張圖片`)
  const startedIn = convId.value
  const u = uid.value
  beginUpload(startedIn)
  try {
    for (const f of files.slice(0, Math.max(room, 0))) {
      const a = (await upload('/v1/attachments', await compressImage(f))) as { id: string }
      // 上傳期間換了對話或離開頁面：附件仍進開始上傳時的對話草稿，正在顯示該對話的畫面會收到通知加進預覽。
      // 已登出或換人登入時不寫入，避免重建上一位使用者的草稿
      if (u && currentUser.value?.uid === u) addDraftAttachment(u, startedIn, a.id)
    }
  } catch (e) {
    showError(e)
  } finally {
    endUpload(startedIn)
  }
}

function removeAttachment(id: string) {
  attachments.value = attachments.value.filter((a) => a.id !== id)
  if (uid.value) removeDraftAttachment(uid.value, convId.value, id)
  discardAttachment(id)
}

// 草稿裡的附件已被後端清理（縮圖回 404）：從草稿移除，不再呼叫刪除
function dropMissingAttachment(id: string) {
  attachments.value = attachments.value.filter((a) => a.id !== id)
  if (uid.value) removeDraftAttachment(uid.value, convId.value, id)
}

function upsert(m: Message) {
  if (!messages.value.some((x) => x.id === m.id)) messages.value.push(m)
}

async function submit() {
  const id = convId.value
  if (!canSend.value || !id) return
  const u = uid.value
  sendError.value = ''
  try {
    await startReply(
      id,
      { text: input.value.trim(), attachment_ids: attachments.value.map((a) => a.id) },
      // 清空畫面與重讀標題由正在看的畫面在 onReplyEvent 處理；這裡只清掉 localStorage 的草稿
      { onUser: () => u && currentUser.value?.uid === u && clearDraft(u, id) },
    )
  } catch (e) {
    // 串流開始前的錯誤：訊息尚未送出，保留輸入內容讓使用者修改
    if (convId.value === id) sendError.value = e instanceof ApiError ? e.message : '送出失敗，請稍後再試'
  }
}

onBeforeUnmount(() => {
  if (titleTimer) clearTimeout(titleTimer)
})
</script>

<template>
  <div class="chat">
    <header class="bar">
      <button type="button" class="icon" aria-label="對話列表" @click="listOpen = true">
        <Icon name="menu" size="lg" />
      </button>
      <div class="title-wrap info-anchor">
        <h1 class="title">{{ title }}</h1>
        <button ref="infoBtn" type="button" class="icon info-btn" aria-label="對話資訊" :aria-expanded="infoOpen" @click="toggleInfo">
          <Icon name="info" size="lg" />
        </button>
        <ConversationInfo
          v-if="infoOpen && conversation"
          :conversation="conversation"
          :stats="stats"
          :deleting="deleting"
          :disabled="sending"
          @delete="askDelete"
          @close="closeInfo"
        />
      </div>
      <button type="button" class="icon" aria-label="新對話" @click="startNew">
        <Icon name="plus" size="lg" />
      </button>
    </header>

    <div ref="scroller" class="messages" @scroll.passive="onScroll">
      <button v-if="next" type="button" class="older" :disabled="loadingOlder" @click="loadOlder">
        {{ loadingOlder ? '載入中…' : '載入更早的訊息' }}
      </button>
      <p v-if="messages.length === 0 && !sending" class="empty">說說今天的花費，例如「午餐 120」，或拍下收據。</p>

      <template v-for="(m, i) in messages" :key="m.id">
        <div v-if="newDay(i)" class="day-sep">{{ dayLabel(m.created_at, today) }}</div>
        <div class="msg" :class="m.role === 'user' ? 'mine' : 'theirs'">
          <template v-if="m.role === 'user'">
            <div class="line">
              <time class="msg-time" :datetime="m.created_at">{{ timeLabel(m.created_at) }}</time>
              <div class="bubble user">
                <div v-if="m.attachment_ids?.length" class="pics">
                  <button
                    v-for="(a, k) in m.attachment_ids"
                    :key="a"
                    type="button"
                    class="pic-btn"
                    aria-label="查看照片"
                    @click="openViewer(m.id, m.attachment_ids, k, $event)"
                  >
                    <AttachmentImg :id="a" :size="96" @loaded="scrollToBottom()" />
                  </button>
                </div>
                <span class="plain"><template v-for="(seg, si) in parseMentions(m.content)" :key="si"><span v-if="'foodId' in seg" class="mention">{{ seg.text }}</span><template v-else>{{ seg.text }}</template></template></span>
              </div>
            </div>
          </template>
          <template v-else>
            <div class="line">
              <div
                class="usage-anchor"
                @click="onAiClick(m, $event)"
                @pointerenter="onAiHover(m, true)"
                @pointerleave="onAiHover(m, false)"
              >
                <div class="bubble ai"><RichText :text="m.content" /></div>
                <UsagePopover v-if="m.usage && openUsageId === m.id" :usage="m.usage" />
              </div>
              <time class="msg-time" :datetime="m.created_at">{{ timeLabel(m.created_at) }}</time>
            </div>
            <div v-if="visibleIds.get(m.id)?.length" class="cards">
              <DraftCard v-for="id in visibleIds.get(m.id)" :key="id" :event-id="id" />
            </div>
          </template>
        </div>
      </template>

      <div v-if="streamingText" class="msg theirs">
        <div class="bubble ai"><RichText :text="streamingText" /></div>
      </div>
      <div v-else-if="sending" class="msg theirs"><div class="bubble ai muted">思考中…</div></div>

      <div v-if="errorEventIds.length" class="cards">
        <DraftCard v-for="id in errorEventIds" :key="id" :event-id="id" />
      </div>
      <div v-if="errorText" class="error" role="alert">{{ errorText }}</div>
    </div>

    <form class="composer" @submit.prevent="submit">
      <div v-if="modelNotice" class="notice-bar model-notice">
        <span>{{ modelNotice }}</span>
      </div>
      <div v-if="attachments.length || uploading" class="previews">
        <div v-for="a in attachments" :key="a.id" class="preview">
          <button
            type="button"
            class="pic-btn"
            aria-label="查看照片"
            @click="openViewer(PENDING, attachments.map((x) => x.id), attachments.indexOf(a), $event)"
          >
            <AttachmentImg :id="a.id" :size="56" @missing="dropMissingAttachment(a.id)" />
          </button>
          <button type="button" class="remove" aria-label="移除圖片" @click="removeAttachment(a.id)"><Icon name="close" size="sm" /></button>
        </div>
        <span v-if="uploading" class="muted">上傳中…</span>
      </div>
      <div class="row">
        <ComposerMenu
          :model="selectedModel"
          :camera-disabled="sending || attachments.length >= MAX_ATTACHMENTS"
          :model-disabled="sending || models.items.length === 0"
          @camera="fileInput?.click()"
          @model="modelOpen = true"
        />
        <input
          ref="fileInput"
          class="sr-only"
          type="file"
          accept="image/jpeg,image/png,image/webp"
          multiple
          tabindex="-1"
          @change="onFiles"
        />
        <textarea
          v-model="input"
          class="input"
          rows="1"
          placeholder="輸入訊息"
          aria-label="訊息"
          data-persisted
          :disabled="sending"
        />
        <button type="submit" class="send" :disabled="!canSend">送出</button>
      </div>
    </form>

    <ConversationList
      v-model="listOpen"
      :current-id="convId"
      @deleted="onListDeleted"
    />

    <ModelPicker v-model="modelOpen" :models="models.items" :current="selectedModel" @select="changeModel" />

    <ConfirmDeleteSheet v-model="confirmOpen" :title="title" :deleting="deleting" @confirm="confirmDelete" />
    <PhotoViewer :ids="viewer?.ids ?? []" :index="viewer?.index ?? null" @update:index="onViewerIndex" />
  </div>
</template>

<style scoped>
.chat {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--bg);
}
.bar {
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 4px 8px;
  border-bottom: 1px solid var(--border);
}
.title-wrap {
  position: relative;
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  justify-content: center;
}
.info-btn {
  color: var(--text-muted);
}
.title {
  min-width: 0;
  margin: 0;
  font-size: var(--fs-lg);
  font-weight: 700;
  text-align: center;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.icon {
  width: var(--tap);
  height: var(--tap);
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: none;
  border: 0;
  border-radius: var(--radius-pill);
  color: var(--text);
  cursor: pointer;
}
.icon:disabled {
  color: var(--border-strong);
  cursor: not-allowed;
}
.notice-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 0 16px;
  min-height: var(--tap);
  background: var(--warn-bg);
  color: var(--warn-text);
  font-size: var(--fs-body-sm);
}
.model-notice {
  margin: 0 calc(var(--gutter) * -1) 8px;
  padding: 0 var(--gutter);
}
.messages {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 16px var(--gutter);
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.older {
  align-self: center;
  min-height: var(--tap);
  padding: 0 16px;
  background: none;
  border: 0;
  color: var(--text-muted);
  font: inherit;
  font-size: var(--fs-md);
  cursor: pointer;
}
.empty {
  margin: auto;
  color: var(--text-muted);
  text-align: center;
}
.msg {
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-width: 85%;
}
.msg.mine {
  align-self: flex-end;
  align-items: flex-end;
}
/* 回覆滿版：文字泡泡依內容寬度，草稿卡片佔滿整列，明細表才有空間 */
.msg.theirs {
  align-self: stretch;
  align-items: flex-start;
  max-width: none;
}
.line {
  display: flex;
  align-items: flex-end;
  gap: 6px;
}
.usage-anchor {
  position: relative;
  min-width: 0;
}
.msg-time {
  flex: none;
  font-size: var(--fs-xs);
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
}
.day-sep {
  align-self: center;
  padding: 2px 10px;
  border-radius: var(--radius-tag);
  background: var(--bg-subtle);
  color: var(--text-muted);
  font-size: var(--fs-sm);
}
.bubble {
  padding: 10px 14px;
  border-radius: var(--radius-card);
  line-height: 1.5;
}
.bubble.user {
  background: var(--accent);
  color: var(--on-accent);
  border-bottom-right-radius: 4px;
}
.bubble.ai {
  background: var(--bg-subtle);
  color: var(--text);
  border-bottom-left-radius: 4px;
}
.mention {
  text-decoration: underline;
  text-underline-offset: 3px;
}
.plain {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.pic-btn {
  padding: 0;
  border: 0;
  background: none;
  display: inline-flex;
  border-radius: var(--radius-control);
  cursor: zoom-in;
}
.pic-btn:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}
.pics {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 6px;
}
.cards {
  display: flex;
  flex-direction: column;
  gap: 8px;
  align-self: stretch;
}
.muted {
  color: var(--text-muted);
  font-size: var(--fs-md);
}
.error {
  align-self: stretch;
  padding: 10px 14px;
  border-radius: var(--radius-card-sm);
  background: var(--danger-soft);
  color: var(--danger);
  font-size: var(--fs-body-sm);
}
.composer {
  border-top: 1px solid var(--border);
  padding: 8px var(--gutter);
  background: var(--bg);
}
.previews {
  display: flex;
  gap: 8px;
  align-items: center;
  padding-bottom: 8px;
  overflow-x: auto;
}
.preview {
  position: relative;
  flex: none;
}
.remove {
  /* 視覺為圖示加 8px 的圓，點擊區用 ::before 擴到 var(--tap) */
  position: absolute;
  top: -8px;
  right: -8px;
  width: calc(var(--icon-sm) + 8px);
  height: calc(var(--icon-sm) + 8px);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0;
  border-radius: var(--radius-pill);
  border: 1px solid var(--border-strong);
  background: var(--bg);
  color: var(--text);
  cursor: pointer;
  line-height: 1;
}
.remove::before {
  content: '';
  position: absolute;
  inset: calc((var(--icon-sm) + 8px - var(--tap)) / 2);
}
.row {
  display: flex;
  align-items: flex-end;
  gap: 6px;
}
.input {
  flex: 1;
  min-width: 0;
  min-height: var(--tap);
  max-height: 140px;
  padding: 10px 14px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  background: var(--bg);
  color: var(--text);
  font: inherit;
  resize: none;
}
.input:disabled {
  background: var(--bg-subtle);
}
.send {
  min-height: var(--tap);
  padding: 0 18px;
  border: 0;
  border-radius: var(--radius-input);
  background: var(--accent);
  color: var(--on-accent);
  font: inherit;
  font-weight: 600;
  cursor: pointer;
}
.send:disabled {
  background: var(--border-strong);
  cursor: not-allowed;
}
</style>
