<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Sheet from '../components/Sheet.vue'
import { api } from '../lib/api'
import type { Conversation } from '../lib/chatTypes'
import { formatDate } from '../lib/dates'
import { showError } from '../lib/notice'

const props = defineProps<{ modelValue: boolean; currentId?: string }>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; deleted: [string] }>()

const router = useRouter()
const items = ref<Conversation[]>([])
const loading = ref(false)
const pending = ref<Conversation | null>(null) // 等待確認刪除的對話
const confirmOpen = ref(false)
const deleting = ref(false)

async function load() {
  loading.value = true
  try {
    const res = await api<{ items: Conversation[] }>('GET', '/v1/conversations')
    items.value = res.items
  } catch (e) {
    showError(e)
  } finally {
    loading.value = false
  }
}

watch(
  () => props.modelValue,
  (open) => {
    if (open) void load()
  },
  { immediate: true },
)

function open(id: string) {
  emit('update:modelValue', false)
  void router.push(`/chat/${id}`)
}

function askDelete(c: Conversation) {
  pending.value = c
  confirmOpen.value = true
}

async function confirmDelete() {
  const c = pending.value
  if (!c || deleting.value) return
  deleting.value = true
  try {
    await api('DELETE', `/v1/conversations/${encodeURIComponent(c.id)}`)
    items.value = items.value.filter((x) => x.id !== c.id)
    emit('deleted', c.id)
  } catch (e) {
    showError(e) // 例如還有草稿（409）：顯示後端訊息，列保留
  } finally {
    deleting.value = false
    confirmOpen.value = false
    pending.value = null
  }
}
</script>

<template>
  <Sheet :model-value="modelValue" title="對話列表" @update:model-value="emit('update:modelValue', $event)">
    <p v-if="loading && items.length === 0" class="hint">讀取中…</p>
    <p v-else-if="items.length === 0" class="hint">還沒有對話</p>
    <ul v-else class="list">
      <li v-for="c in items" :key="c.id" class="row" :class="{ current: c.id === currentId }">
        <button type="button" class="open" @click="open(c.id)">
          <span class="name">{{ c.title || '新對話' }}</span>
          <span class="when">{{ formatDate(c.last_active_at) }}</span>
        </button>
        <button type="button" class="delete" :aria-label="`刪除 ${c.title || '新對話'}`" @click="askDelete(c)">刪除</button>
      </li>
    </ul>
  </Sheet>

  <Sheet v-model="confirmOpen" title="刪除對話">
    <p class="confirm-text">確定要刪除「{{ pending?.title || '新對話' }}」？對話與其中的訊息會一併刪除，刪除後無法復原。</p>
    <div class="confirm-actions">
      <button type="button" class="cancel" @click="confirmOpen = false">取消</button>
      <button type="button" class="danger" :disabled="deleting" @click="confirmDelete">確認刪除</button>
    </div>
  </Sheet>
</template>

<style scoped>
.hint {
  color: var(--text-muted);
  text-align: center;
  padding: 24px 0;
}
.list {
  list-style: none;
  margin: 0;
  padding: 0;
}
.row {
  display: flex;
  align-items: center;
  gap: 8px;
  border-bottom: 1px solid var(--border);
}
.row.current .name {
  color: var(--accent);
}
.open {
  flex: 1;
  min-width: 0;
  min-height: var(--tap);
  display: flex;
  justify-content: space-between;
  gap: 12px;
  align-items: center;
  background: none;
  border: 0;
  font: inherit;
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.name {
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.when {
  color: var(--text-muted);
  font-size: 13px;
  flex: none;
}
.delete {
  min-height: var(--tap);
  min-width: var(--tap);
  background: none;
  border: 0;
  color: var(--danger);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}
.confirm-text {
  margin: 0 0 16px;
  line-height: 1.6;
}
.confirm-actions {
  display: flex;
  gap: 8px;
}
.confirm-actions button {
  flex: 1;
  min-height: var(--tap);
  border-radius: var(--radius-input);
  font: inherit;
  font-weight: 600;
  cursor: pointer;
}
.cancel {
  background: var(--bg);
  border: 1px solid var(--border-strong);
  color: var(--text);
}
.danger {
  background: var(--danger);
  border: 0;
  color: var(--on-accent);
}
.danger:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}
</style>
