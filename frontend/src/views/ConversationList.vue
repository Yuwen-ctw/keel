<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import Sheet from '../components/Sheet.vue'
import { api } from '../lib/api'
import type { Conversation } from '../lib/chatTypes'
import { formatDate } from '../lib/dates'
import { showError } from '../lib/notice'

const props = defineProps<{ modelValue: boolean; currentId?: string }>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; archived: [string] }>()

const router = useRouter()
const items = ref<Conversation[]>([])
const loading = ref(false)

async function load() {
  loading.value = true
  try {
    const res = await api<{ items: Conversation[] }>('GET', '/v1/conversations?include_archived=false')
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

async function archive(c: Conversation) {
  try {
    await api('PATCH', `/v1/conversations/${encodeURIComponent(c.id)}`, { archived: true })
    items.value = items.value.filter((x) => x.id !== c.id)
    emit('archived', c.id)
  } catch (e) {
    showError(e)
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
        <button type="button" class="archive" :aria-label="`封存 ${c.title || '新對話'}`" @click="archive(c)">封存</button>
      </li>
    </ul>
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
.archive {
  min-height: var(--tap);
  min-width: var(--tap);
  background: none;
  border: 0;
  color: var(--text-muted);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}
</style>
