<script setup lang="ts">
import Sheet from './Sheet.vue'

// 刪除對話的確認框：對話列表與對話資訊卡共用
defineProps<{ modelValue: boolean; title: string; deleting: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; confirm: [] }>()
</script>

<template>
  <Sheet :model-value="modelValue" title="刪除對話" @update:model-value="emit('update:modelValue', $event)">
    <p class="confirm-text">確定要刪除「{{ title }}」？對話與其中的訊息會一併刪除，刪除後無法復原。</p>
    <div class="confirm-actions">
      <button type="button" class="cancel" @click="emit('update:modelValue', false)">取消</button>
      <button type="button" class="danger" :disabled="deleting" @click="emit('confirm')">確認刪除</button>
    </div>
  </Sheet>
</template>

<style scoped>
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
