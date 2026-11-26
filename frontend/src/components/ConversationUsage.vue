<script setup lang="ts">
import { ref } from 'vue'
import type { ConversationUsage } from '../lib/chatTypes'

defineProps<{ usage: ConversationUsage }>()

const open = ref(false)
const fmt = (n: number) => n.toLocaleString('en-US')
</script>

<template>
  <div class="conv-usage">
    <button type="button" class="total" :aria-expanded="open" @click="open = !open">
      累計 {{ fmt(usage.tokens) }} tokens
    </button>
    <ul v-if="open" class="by-model">
      <li v-for="u in usage.by_model" :key="u.model">
        <span class="name">{{ u.model }}</span>
        <span>{{ u.calls }} 次呼叫 · {{ fmt(u.tokens) }} tokens</span>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.conv-usage {
  padding: 0 16px;
  background: var(--bg-subtle);
  color: var(--text-muted);
  font-size: 14px;
  font-variant-numeric: tabular-nums;
}
.total {
  min-height: var(--tap);
  padding: 0;
  background: none;
  border: 0;
  color: inherit;
  font: inherit;
  cursor: pointer;
}
.by-model {
  margin: 0;
  padding: 0 0 8px;
  list-style: none;
  font-size: 13px;
}
.by-model li {
  display: flex;
  justify-content: space-between;
  gap: 8px;
}
.name {
  overflow-wrap: anywhere;
}
</style>
