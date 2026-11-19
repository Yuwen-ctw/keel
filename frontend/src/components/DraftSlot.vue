<script setup lang="ts">
import { ref, watchEffect } from 'vue'
import { api } from '../lib/api'
import { formatDate } from '../lib/dates'

// Task 4 會把這個元件換成完整的 DraftCard，維持 props `eventId` 不變即可。
const props = defineProps<{ eventId: string }>()

interface EventSummary {
  id: string
  status: 'draft' | 'confirmed' | 'discarded' | string
  occurred_on: string
  note: string
}

const ev = ref<EventSummary | null>(null)
const failed = ref(false)

watchEffect(async () => {
  const id = props.eventId
  failed.value = false
  try {
    const res = await api<EventSummary>('GET', `/v1/events/${id}`)
    if (id === props.eventId) ev.value = res
  } catch {
    if (id === props.eventId) failed.value = true
  }
})

const statusText: Record<string, string> = { draft: '待確認', confirmed: '已入帳', discarded: '已捨棄' }
</script>

<template>
  <div class="slot" data-testid="draft-slot">
    <template v-if="ev">
      <span class="note">{{ ev.note || '事件' }}</span>
      <span class="meta">{{ formatDate(ev.occurred_on) }} · {{ statusText[ev.status] ?? ev.status }}</span>
    </template>
    <span v-else class="meta">{{ failed ? '無法讀取事件' : '讀取中…' }}</span>
  </div>
</template>

<style scoped>
.slot {
  display: flex;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-card-sm);
  background: var(--bg);
  font-size: 14px;
}
.note {
  font-weight: 600;
  overflow-wrap: anywhere;
}
.meta {
  color: var(--text-muted);
  white-space: nowrap;
}
</style>
