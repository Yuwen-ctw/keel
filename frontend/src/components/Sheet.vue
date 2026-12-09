<script setup lang="ts">
import Icon from './Icon.vue'
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'

// fixed：高度固定為上限，不隨內容伸縮（內容會在載入時變動的面板使用）。
// full：占滿可視高度；標題、header 插槽與 footer 插槽固定，只有內容區捲動（切換內容時高度不變）
const props = defineProps<{ modelValue: boolean; title: string; fixed?: boolean; full?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean] }>()

const panel = ref<HTMLElement | null>(null)
let opener: HTMLElement | null = null

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

function close() {
  emit('update:modelValue', false)
}

function focusables(): HTMLElement[] {
  return panel.value ? Array.from(panel.value.querySelectorAll<HTMLElement>(FOCUSABLE)) : []
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.stopPropagation()
    close()
    return
  }
  if (e.key !== 'Tab') return
  const items = focusables()
  if (items.length === 0) {
    e.preventDefault()
    panel.value?.focus()
    return
  }
  const first = items[0]
  const last = items[items.length - 1]
  const active = document.activeElement
  if (e.shiftKey && (active === first || active === panel.value)) {
    e.preventDefault()
    last.focus()
  } else if (!e.shiftKey && active === last) {
    e.preventDefault()
    first.focus()
  }
}

// 拉桿與標題列可往下拖：超過面板高度 30% 或放開前速度超過 0.5 px/ms 就關閉，否則彈回
const CLOSE_RATIO = 0.3
const CLOSE_SPEED = 0.5
const SPEED_WINDOW = 100 // 放開速度取最近 100ms 的平均，停住或抬手抖動不會誤判
const shift = ref(0)
const dragging = ref(false)
let startY = 0
let samples: { y: number; t: number }[] = []

function record(y: number) {
  const t = performance.now()
  samples.push({ y, t })
  while (samples.length > 1 && samples[0].t < t - SPEED_WINDOW) samples.shift()
}

function releaseSpeed(): number {
  if (samples.length < 2) return 0
  const a = samples[0]
  const b = samples[samples.length - 1]
  return b.t > a.t ? (b.y - a.y) / (b.t - a.t) : 0
}

function onDown(e: PointerEvent) {
  if ((e.target as HTMLElement).closest('button')) return
  if (e.isPrimary === false || e.button !== 0) return
  dragging.value = true
  startY = e.clientY
  samples = []
  record(e.clientY)
  ;(e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId)
}

function onMove(e: PointerEvent) {
  if (!dragging.value || e.isPrimary === false) return
  // 滑鼠在面板外放開、回來時已沒有按鍵：當作取消
  if (e.pointerType === 'mouse' && e.buttons === 0) return onCancel()
  record(e.clientY)
  shift.value = Math.max(0, e.clientY - startY)
}

function onUp(e: PointerEvent) {
  if (!dragging.value || e.isPrimary === false) return
  dragging.value = false
  record(e.clientY)
  const dy = Math.max(0, e.clientY - startY)
  const height = panel.value?.getBoundingClientRect().height ?? 0
  shift.value = 0
  if (dy > CLOSE_RATIO * height || releaseSpeed() > CLOSE_SPEED) close()
}

function onCancel() {
  dragging.value = false
  shift.value = 0
}

watch(
  () => props.modelValue,
  async (open) => {
    shift.value = 0
    dragging.value = false
    if (open) {
      opener = document.activeElement as HTMLElement | null
      await nextTick()
      const items = focusables()
      ;(items[0] ?? panel.value)?.focus()
    } else {
      opener?.focus?.()
      opener = null
    }
  },
)

onBeforeUnmount(() => {
  opener?.focus?.()
})
</script>

<template>
  <Teleport to="body">
    <div v-if="modelValue" class="backdrop" data-testid="sheet-backdrop" @click.self="close" @keydown="onKeydown">
      <div
        ref="panel"
        class="panel"
        :class="{ dragging, fixed, full }"
        :style="shift ? { transform: `translateY(${shift}px)` } : undefined"
        role="dialog"
        aria-modal="true"
        :aria-label="title"
        tabindex="-1"
      >
        <div class="grab" @pointerdown="onDown" @pointermove="onMove" @pointerup="onUp" @pointercancel="onCancel" @lostpointercapture="onCancel">
          <div class="handle" aria-hidden="true" />
          <header class="head">
            <h2 class="title">{{ title }}</h2>
            <button type="button" class="close" aria-label="關閉" @click="close">
              <Icon name="close" />
            </button>
          </header>
        </div>
        <div v-if="$slots.header" class="sheet-head"><slot name="header" /></div>
        <div class="body sheet-body"><slot /></div>
        <div v-if="$slots.footer" class="sheet-foot"><slot name="footer" /></div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.backdrop {
  position: fixed;
  inset: 0;
  z-index: 100;
  display: flex;
  align-items: flex-end;
  justify-content: center;
  background: var(--scrim);
}
.panel {
  width: 100%;
  max-width: var(--content-max);
  max-height: 90dvh;
  display: flex;
  flex-direction: column;
  background: var(--bg);
  border-radius: var(--radius-card) var(--radius-card) 0 0;
  padding-bottom: env(safe-area-inset-bottom, 0px);
  transition: transform 0.2s ease;
}
.panel.fixed {
  height: 90dvh;
}
/* 滿版：高度固定為可視高度，不依內容；內容區（.sheet-body）在中間伸縮並自己捲動 */
.panel.full {
  height: 100dvh;
  max-height: 100dvh;
  border-radius: 0;
  padding-top: env(safe-area-inset-top, 0px);
}
.sheet-head {
  flex: none;
  padding: 8px 18px 0;
  border-bottom: 1px solid var(--border);
}
.sheet-foot {
  flex: none;
  padding: 10px 18px;
  border-top: 1px solid var(--border);
}
.panel.dragging {
  transition: none;
}
.panel:focus {
  outline: none;
}
.grab {
  touch-action: none;
  user-select: none;
  -webkit-user-select: none;
  border-bottom: 1px solid var(--border);
}
.handle {
  width: 40px;
  height: 5px;
  margin: 6px auto 0;
  border-radius: 3px;
  background: var(--border-strong);
}
.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 8px 4px 18px;
}
@media (prefers-reduced-motion: reduce) {
  .panel {
    transition: none;
  }
}
.title {
  font-size: var(--fs-lg);
  font-weight: 700;
}
.close {
  width: var(--tap);
  height: var(--tap);
  border: 0;
  background: transparent;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 0;
}
.body {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: 16px 18px 20px;
}
</style>
