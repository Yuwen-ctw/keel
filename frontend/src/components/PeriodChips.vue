<script setup lang="ts">
// 紀錄頁共用的期間標籤列與自訂期間欄位；期間選項由各頁傳入，驗證與錯誤訊息留在各頁
defineProps<{ periods: { key: string; label: string }[] }>()
const period = defineModel<string>({ required: true })
const from = defineModel<string>('from', { required: true })
const to = defineModel<string>('to', { required: true })
</script>

<template>
  <div class="chips" role="group" aria-label="期間">
    <button
      v-for="p in periods"
      :key="p.key"
      type="button"
      class="chip"
      :aria-pressed="period === p.key"
      @click="period = p.key"
    >{{ p.label }}</button>
  </div>
  <div v-if="period === 'custom'" class="custom">
    <input v-model="from" type="date" aria-label="起始日期" />
    <span>～</span>
    <input v-model="to" type="date" aria-label="結束日期" />
  </div>
</template>

<style scoped>
.chips {
  display: flex;
  gap: 6px;
  overflow-x: auto;
}
.chip {
  flex: none;
  min-height: var(--tap);
  padding: 0 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-tag);
  background: var(--bg);
  color: var(--text);
  font: inherit;
  font-size: var(--fs-md);
  cursor: pointer;
}
.chip[aria-pressed='true'] {
  background: var(--accent);
  border-color: var(--accent);
  color: var(--on-accent);
  font-weight: 600;
}
.custom {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.custom input {
  min-height: var(--tap);
}
</style>
