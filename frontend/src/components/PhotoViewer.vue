<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import Icon from './Icon.vue'
import { acquireAttachment, releaseAttachment, type AttachmentEntry } from '../lib/attachmentUrls'

// 照片大圖：深色全螢幕，等比例完整顯示；同一組多張時可左右切換（不循環）。
// 開啟期間引用整組照片的網址（與縮圖共用，不再下載），關閉或卸載時釋放。
const props = defineProps<{ ids: string[]; index: number | null }>()
const emit = defineEmits<{ 'update:index': [value: number | null] }>()

const SWIPE_MIN = 50 // 水平位移超過這個像素才算滑動
const ZOOM_MIN = 1.01 // 縮放比例超過這個值才算放大（部分瀏覽器未放大時回報略大於 1）

const closeBtn = ref<HTMLButtonElement | null>(null)
const root = ref<HTMLElement | null>(null)
const zoomed = ref(false) // 頁面被兩指放大中：不判斷滑動，交給瀏覽器平移
const entries = shallowRef<Record<string, AttachmentEntry>>({}) // shallow：保留各項的 ref，不被自動拆開
let held: string[] = []
let opener: HTMLElement | null = null

const isOpen = computed(() => props.index !== null)
const current = computed(() => (props.index === null ? null : (entries.value[props.ids[props.index]] ?? null)))
const multi = computed(() => props.ids.length > 1)
const hasPrev = computed(() => multi.value && props.index !== null && props.index > 0)
const hasNext = computed(() => multi.value && props.index !== null && props.index < props.ids.length - 1)

function hold(ids: string[]) {
  const next: Record<string, AttachmentEntry> = {}
  for (const id of ids) next[id] = acquireAttachment(id)
  release()
  held = [...ids]
  entries.value = next
}

function release() {
  for (const id of held) releaseAttachment(id)
  held = []
  entries.value = {}
}

watch(
  () => [isOpen.value, props.ids] as const,
  async ([open], prev) => {
    const wasOpen = prev?.[0] ?? false
    if (open) {
      hold(props.ids)
      if (!wasOpen) {
        listen(true)
        opener = document.activeElement as HTMLElement | null
        await nextTick()
        closeBtn.value?.focus()
      }
    } else if (wasOpen) {
      release()
      listen(false)
      opener?.focus?.()
      opener = null
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  release()
  listen(false)
  opener?.focus?.()
})

function close() {
  emit('update:index', null)
}
function prev() {
  if (hasPrev.value) emit('update:index', props.index! - 1)
}
function next() {
  if (hasNext.value) emit('update:index', props.index! + 1)
}

function updateZoom() {
  zoomed.value = (window.visualViewport?.scale ?? 1) > ZOOM_MIN
}

// 鍵盤與縮放的監聽只在開啟期間註冊。鍵盤掛在 document：點圖片或點掉 ‹ › 後焦點會落到頁面上，仍要能用 Esc 與方向鍵。
function listen(on: boolean) {
  const vv = window.visualViewport
  if (on) {
    document.addEventListener('keydown', onKeydown)
    vv?.addEventListener('resize', updateZoom)
    updateZoom()
  } else {
    document.removeEventListener('keydown', onKeydown)
    vv?.removeEventListener('resize', updateZoom)
  }
}

function onKeydown(e: KeyboardEvent) {
  if (e.altKey || e.ctrlKey || e.metaKey) return // 交給瀏覽器的快捷鍵（例如 Alt+← 上一頁）
  if (e.key === 'Escape') {
    e.stopPropagation()
    close()
  } else if (e.key === 'ArrowLeft') prev()
  else if (e.key === 'ArrowRight') next()
  else if (e.key === 'Tab') trapTab(e)
}

// 焦點只在大圖的按鈕之間循環（aria-modal）
function trapTab(e: KeyboardEvent) {
  const items = root.value ? Array.from(root.value.querySelectorAll<HTMLElement>('button')) : []
  if (items.length === 0) return
  e.preventDefault()
  const i = items.indexOf(document.activeElement as HTMLElement)
  const n = items.length
  const to = i < 0 ? (e.shiftKey ? n - 1 : 0) : (i + (e.shiftKey ? -1 : 1) + n) % n
  items[to].focus()
}

// 滑動：只追蹤單指；兩指以上（原生放大）不算滑動。滑動後緊接的 click 不當成點背景。
const pointers = new Set<number>()
let start: { x: number; y: number } | null = null
let swiped = false

function onPointerDown(e: PointerEvent) {
  pointers.add(e.pointerId)
  start = pointers.size === 1 ? { x: e.clientX, y: e.clientY } : null
  swiped = false
}
function onPointerUp(e: PointerEvent) {
  pointers.delete(e.pointerId)
  if (!start) return
  updateZoom()
  if (zoomed.value) {
    start = null
    return
  }
  const dx = e.clientX - start.x
  const dy = e.clientY - start.y
  start = null
  if (Math.abs(dx) < SWIPE_MIN || Math.abs(dx) < Math.abs(dy)) return
  swiped = true
  if (dx < 0) next()
  else prev()
}
function onPointerCancel(e: PointerEvent) {
  pointers.delete(e.pointerId)
  start = null
}
function onBackdropClick(e: MouseEvent) {
  if (swiped) {
    swiped = false
    return
  }
  if (e.target === e.currentTarget) close()
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="isOpen"
      ref="root"
      class="viewer"
      :class="{ zoomed }"
      role="dialog"
      aria-modal="true"
      aria-label="照片"
      @click="onBackdropClick"
      @pointerdown="onPointerDown"
      @pointerup="onPointerUp"
      @pointercancel="onPointerCancel"
    >
      <img v-if="current?.url.value" class="photo" :src="current.url.value" alt="附件圖片" draggable="false" />
      <span v-else class="ph" />
      <button ref="closeBtn" type="button" class="btn close" aria-label="關閉" @click="close">
        <Icon name="close" />
      </button>
      <button v-if="hasPrev" type="button" class="btn nav prev" aria-label="上一張" @click="prev">
        <Icon name="back" />
      </button>
      <button v-if="hasNext" type="button" class="btn nav next" aria-label="下一張" @click="next">
        <Icon name="forward" />
      </button>
      <span v-if="multi" class="pos">{{ (index ?? 0) + 1 }} / {{ ids.length }}</span>
    </div>
  </Teleport>
</template>

<style scoped>
.viewer {
  position: fixed;
  inset: 0;
  z-index: 200;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgb(0 0 0 / 0.92);
  overscroll-behavior: contain;
  touch-action: pan-y pinch-zoom;
  padding: env(safe-area-inset-top, 0px) env(safe-area-inset-right, 0px) env(safe-area-inset-bottom, 0px)
    env(safe-area-inset-left, 0px);
}
.viewer.zoomed {
  touch-action: auto;
}
.photo {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
  user-select: none;
}
.ph {
  width: 64px;
  height: 64px;
  border-radius: var(--radius-control);
  background: rgb(255 255 255 / 0.08);
}
.btn {
  position: absolute;
  width: var(--tap);
  height: var(--tap);
  border: 0;
  border-radius: 50%;
  background: rgb(0 0 0 / 0.45);
  color: #fff;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 0;
  cursor: pointer;
}
.close {
  top: calc(env(safe-area-inset-top, 0px) + 8px);
  right: calc(env(safe-area-inset-right, 0px) + 8px);
}
.nav {
  top: 50%;
  transform: translateY(-50%);
}
.prev {
  left: calc(env(safe-area-inset-left, 0px) + 8px);
}
.next {
  right: calc(env(safe-area-inset-right, 0px) + 8px);
}
.pos {
  position: absolute;
  bottom: calc(env(safe-area-inset-bottom, 0px) + 16px);
  left: 50%;
  transform: translateX(-50%);
  color: #fff;
  font-size: var(--fs-sm);
  font-variant-numeric: tabular-nums;
}
</style>
