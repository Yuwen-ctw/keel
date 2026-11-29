<script setup lang="ts">
import Button from './Button.vue'

// 明細表單底部：一般錯誤訊息、額外按鈕（左側）、取消與儲存
defineProps<{ error?: string; saving?: boolean }>()
const emit = defineEmits<{ cancel: [] }>()
</script>

<template>
  <p v-if="error" class="err" role="alert">{{ error }}</p>
  <div class="actions">
    <div class="extra"><slot name="extra" /></div>
    <Button variant="secondary" :disabled="saving" @click="emit('cancel')">取消</Button>
    <Button type="submit" :disabled="saving">{{ saving ? '儲存中…' : '儲存' }}</Button>
  </div>
</template>

<style scoped>
.err {
  color: var(--danger);
  font-size: var(--fs-md);
  margin: 0;
}
.actions {
  display: flex;
  gap: 10px;
  justify-content: flex-end;
}
.extra {
  margin-right: auto;
  display: flex;
  gap: 10px;
}
</style>
