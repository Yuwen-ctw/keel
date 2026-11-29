<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from 'vue'

// 單行省略的名稱；被截斷時點擊顯示全名提示框（不往上傳），沒截斷則事件照常往上傳
defineOptions({ inheritAttrs: false })
defineProps<{ text: string }>()

const el = ref<HTMLElement | null>(null)
const tip = ref<HTMLElement | null>(null)
const open = ref(false)
const ready = ref(false)
const pos = ref({ top: 0, left: 0 })

async function onClick(e: MouseEvent) {
  const n = el.value
  if (!n || n.scrollWidth <= n.clientWidth) return
  e.stopPropagation()
  if (open.value) return close()
  const rect = n.getBoundingClientRect()
  // 先在 left:0、隱藏狀態量自然寬度，再定位並顯示
  pos.value = { top: rect.bottom + 4, left: 0 }
  ready.value = false
  open.value = true
  document.addEventListener('pointerdown', onPointerDown, true)
  window.addEventListener('scroll', close, true)
  // 下一個 tick 才量得到提示框寬度，再夾在畫面左右 16px 內
  await nextTick()
  if (!open.value) return // 等待期間已關閉就不再寫入位置
  const w = tip.value?.offsetWidth ?? 0
  const max = window.innerWidth - 16 - w
  pos.value = { top: pos.value.top, left: Math.max(16, Math.min(rect.left, max)) }
  ready.value = true
}

function onPointerDown(e: Event) {
  if (!el.value?.contains(e.target as Node)) close()
}

function close() {
  open.value = false
  ready.value = false
  document.removeEventListener('pointerdown', onPointerDown, true)
  window.removeEventListener('scroll', close, true)
}

onBeforeUnmount(close)
</script>

<template>
  <span ref="el" class="tn" v-bind="$attrs" data-testid="truncated-name" @click="onClick">{{ text }}</span>
  <Teleport to="body">
    <div
      v-if="open"
      ref="tip"
      class="tn-tip"
      role="tooltip"
      data-testid="truncated-tip"
      :style="{ top: pos.top + 'px', left: pos.left + 'px', visibility: ready ? 'visible' : 'hidden' }"
    >{{ text }}</div>
  </Teleport>
</template>

<style scoped>
.tn {
  display: block;
  /* 位於 flex 容器時撐滿剩餘寬度並允許縮小；非 flex 父層時這兩項無作用 */
  flex: 1 1 0;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.tn-tip {
  position: fixed;
  z-index: 100;
  max-width: calc(100vw - 32px);
  padding: 6px 10px;
  border-radius: var(--radius-control);
  background: var(--text);
  color: var(--bg);
  font-size: var(--fs-sm);
  line-height: 1.4;
  overflow-wrap: anywhere;
}
</style>
