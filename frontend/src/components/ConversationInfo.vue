<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from 'vue'
import { infoTimeLabel } from '../lib/chatTime'
import type { Conversation, ConversationStats } from '../lib/chatTypes'
import { todayTaipei } from '../lib/dates'

const props = defineProps<{
  conversation: Conversation
  stats: ConversationStats | null
  deleting: boolean
  disabled: boolean
}>()
const emit = defineEmits<{ delete: []; close: [] }>()

// 卡片開著時按 Escape 關閉（焦點不一定在卡片內，例如仍在 ⓘ 上）
function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') emit('close')
}
onMounted(() => document.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => document.removeEventListener('keydown', onKeydown))

const fmt = (n: number) => n.toLocaleString('en-US')
const created = computed(() => infoTimeLabel(props.conversation.created_at, todayTaipei()))
// 兩個以上模型才列明細，依 tokens 由大到小
const breakdown = computed(() =>
  props.stats && props.stats.by_model.length >= 2
    ? [...props.stats.by_model].sort((a, b) => b.tokens - a.tokens)
    : [],
)
</script>

<template>
  <div class="info" role="dialog" aria-label="對話資訊">
    <dl class="list">
      <div class="row">
        <dt>建立</dt>
        <dd>{{ created }}</dd>
      </div>
      <div class="row">
        <dt>訊息</dt>
        <dd>{{ stats ? `${fmt(stats.messages)} 則` : '—' }}</dd>
      </div>
      <div class="row">
        <dt>Token</dt>
        <dd>{{ stats ? fmt(stats.tokens) : '—' }}</dd>
      </div>
    </dl>
    <ul v-if="breakdown.length" class="by-model">
      <li v-for="u in breakdown" :key="u.model">
        <span class="name">{{ u.model }}</span>
        <span>{{ fmt(u.tokens) }}</span>
      </li>
    </ul>
    <hr class="sep" />
    <button type="button" class="delete" :disabled="disabled || deleting" @click="emit('delete')">
      {{ deleting ? '刪除中…' : '刪除對話' }}
    </button>
  </div>
</template>

<style scoped>
.info {
  position: absolute;
  top: 100%;
  left: 50%;
  transform: translateX(-50%);
  z-index: 20;
  width: min(280px, calc(100vw - 2 * var(--gutter)));
  padding: 12px 16px 4px;
  background: var(--bg);
  border: 1px solid var(--border);
  border-radius: var(--radius-card);
  box-shadow: 0 4px 16px rgb(0 0 0 / 12%);
  font-size: var(--fs-body-sm);
  font-variant-numeric: tabular-nums;
}
.list {
  margin: 0;
}
.row {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 3px 0;
}
dt {
  color: var(--text-muted);
}
dd {
  margin: 0;
  color: var(--text);
}
.by-model {
  margin: 0;
  padding: 0 0 0 16px;
  list-style: none;
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.by-model li {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 2px 0;
}
.name {
  overflow-wrap: anywhere;
}
.sep {
  margin: 8px 0 0;
  border: 0;
  border-top: 1px solid var(--border);
}
.delete {
  width: 100%;
  min-height: var(--tap);
  background: none;
  border: 0;
  color: var(--danger);
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.delete:disabled {
  color: var(--border-strong);
  cursor: not-allowed;
}
</style>
