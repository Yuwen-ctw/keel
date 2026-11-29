<script setup lang="ts">
import Icon from './Icon.vue'
import { nextTick, onBeforeUnmount, onMounted, ref, useId } from 'vue'

defineProps<{ model: string; cameraDisabled: boolean; modelDisabled: boolean }>()
const emit = defineEmits<{ camera: []; model: [] }>()

const open = ref(false)
const root = ref<HTMLElement | null>(null)
const card = ref<HTMLElement | null>(null)
const toggleBtn = ref<HTMLButtonElement | null>(null)
const cardId = `composer-menu-${useId()}`

// 展開時焦點移到第一個可用的項目；沒有可用項目時留在 ＋
async function toggle() {
  open.value = !open.value
  if (!open.value) return
  await nextTick()
  card.value?.querySelector<HTMLButtonElement>('button:not([disabled])')?.focus()
}

function choose(name: 'camera' | 'model') {
  open.value = false
  if (name === 'camera') emit('camera')
  else emit('model')
}

// Escape 收合，焦點回到 ＋
function onKeydown(e: KeyboardEvent) {
  if (e.key !== 'Escape' || !open.value) return
  e.stopPropagation()
  open.value = false
  toggleBtn.value?.focus()
}

// 點選單以外的地方就收合
function onOutside(e: Event) {
  if (open.value && root.value && !root.value.contains(e.target as Node)) open.value = false
}

onMounted(() => document.addEventListener('pointerdown', onOutside))
onBeforeUnmount(() => document.removeEventListener('pointerdown', onOutside))
</script>

<template>
  <div ref="root" class="composer-menu" @keydown="onKeydown">
    <div v-if="open" :id="cardId" ref="card" class="card">
      <button type="button" class="item" :disabled="cameraDisabled" @click="choose('camera')">
        <Icon name="camera" size="sm" />
        <span class="label">相機／圖片</span>
      </button>
      <button type="button" class="item" :disabled="modelDisabled" @click="choose('model')">
        <Icon name="sparkle" size="sm" />
        <span class="label">模型</span>
        <span class="current">{{ model }}</span>
      </button>
    </div>
    <button
      ref="toggleBtn"
      type="button"
      class="toggle"
      :aria-label="open ? '收合' : '更多功能'"
      :aria-expanded="open"
      :aria-controls="open ? cardId : undefined"
      @click="toggle"
    >
      <Icon :name="open ? 'close' : 'plus'" />
    </button>
  </div>
</template>

<style scoped>
.composer-menu {
  position: relative;
  flex: none;
}
.toggle {
  width: var(--tap);
  height: var(--tap);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 0;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-pill);
  background: var(--bg);
  color: var(--text);
  cursor: pointer;
}
.toggle[aria-expanded='true'] {
  background: var(--bg-subtle);
}
.card {
  position: absolute;
  left: 0;
  bottom: calc(100% + 8px);
  z-index: 20;
  min-width: 220px;
  padding: 6px;
  background: var(--bg);
  border: 1px solid var(--border);
  border-radius: var(--radius-card-sm);
  box-shadow: 0 8px 24px var(--scrim);
}
.item {
  width: 100%;
  min-height: var(--tap);
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 10px;
  border: 0;
  border-radius: var(--radius-control);
  background: none;
  color: var(--text);
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.item:hover:not(:disabled) {
  background: var(--bg-subtle);
}
.item:disabled {
  color: var(--text-muted);
  opacity: 0.5;
  cursor: not-allowed;
}
.label {
  flex: 1;
}
.current {
  max-width: 7.3333rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--fs-sm);
  color: var(--text-muted);
}
.item:disabled .current {
  color: inherit;
}
</style>
