<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'

defineProps<{ model: string; cameraDisabled: boolean; modelDisabled: boolean }>()
const emit = defineEmits<{ camera: []; model: [] }>()

const open = ref(false)
const root = ref<HTMLElement | null>(null)

function choose(name: 'camera' | 'model') {
  open.value = false
  if (name === 'camera') emit('camera')
  else emit('model')
}

// 點選單以外的地方就收合
function onOutside(e: Event) {
  if (open.value && root.value && !root.value.contains(e.target as Node)) open.value = false
}

onMounted(() => document.addEventListener('pointerdown', onOutside))
onBeforeUnmount(() => document.removeEventListener('pointerdown', onOutside))
</script>

<template>
  <div ref="root" class="composer-menu">
    <div v-if="open" class="card" role="menu">
      <button type="button" class="item" role="menuitem" :disabled="cameraDisabled" @click="choose('camera')">
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M4 8h3l2-3h6l2 3h3v11H4z" />
          <circle cx="12" cy="13" r="3.5" />
        </svg>
        <span class="label">相機／圖片</span>
      </button>
      <button type="button" class="item" role="menuitem" :disabled="modelDisabled" @click="choose('model')">
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z" />
          <path d="M19 16l.7 2.3L22 19l-2.3.7L19 22l-.7-2.3L16 19l2.3-.7z" />
        </svg>
        <span class="label">模型</span>
        <span class="current">{{ model }}</span>
      </button>
    </div>
    <button
      type="button"
      class="toggle"
      :aria-label="open ? '收合' : '更多功能'"
      :aria-expanded="open"
      @click="open = !open"
    >
      <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
        <path v-if="open" d="M6 6l12 12M18 6L6 18" />
        <path v-else d="M12 5v14M5 12h14" />
      </svg>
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
  color: var(--border-strong);
  cursor: not-allowed;
}
.label {
  flex: 1;
}
.current {
  max-width: 110px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12px;
  color: var(--text-muted);
}
.item:disabled .current {
  color: inherit;
}
</style>
