<script setup lang="ts">
import { computed } from 'vue'

// balance 為預算剩餘（字串）；max 為各預算剩餘中的最大值，作為 100% 的基準。
// 數值只用於計算長度，顯示金額由父層用 formatMoney 處理。
const props = defineProps<{ balance: string; max: string }>()

const over = computed(() => props.balance.trim().startsWith('-'))
const pct = computed(() => {
  if (over.value) return 100
  const b = Number(props.balance)
  const m = Number(props.max)
  if (!(m > 0) || !(b > 0)) return 0
  return Math.min(100, (b / m) * 100)
})
</script>

<template>
  <div class="track" :class="{ over }" aria-hidden="true">
    <div class="fill" :style="{ width: pct + '%' }" />
  </div>
</template>

<style scoped>
.track {
  height: 8px;
  background: var(--border);
  border-radius: 4px;
}
.track.over {
  background: var(--danger-soft);
}
.fill {
  height: 8px;
  background: var(--accent);
  border-radius: 4px;
}
.over .fill {
  background: var(--danger);
}
</style>
