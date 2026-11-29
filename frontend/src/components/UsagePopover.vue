<script setup lang="ts">
import type { MessageUsage } from '../lib/chatTypes'

defineProps<{ usage: MessageUsage }>()
</script>

<template>
  <div class="usage-pop" role="tooltip">
    <div>{{ usage.model }}</div>
    <div>{{ usage.calls }} 次呼叫 · {{ usage.tokens.toLocaleString('en-US') }} tokens</div>
  </div>
</template>

<style scoped>
.usage-pop {
  position: absolute;
  /* 往上展開：最常查看的是最新一則回覆，它在捲動區底部，往下會被裁掉 */
  bottom: calc(100% + 4px);
  left: 0;
  z-index: 5;
  padding: 6px 10px;
  border-radius: 8px;
  background: var(--bg);
  color: var(--text-muted);
  box-shadow: 0 2px 8px rgb(0 0 0 / 0.15);
  font-size: var(--fs-sm);
  line-height: 1.5;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
</style>
