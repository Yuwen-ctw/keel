<script setup lang="ts">
import Button from './Button.vue'

// 「移除這一項」按鈕：按下後換成確認列（確定移除、取消）。
// confirming 可由上層以 v-model 接管，讓上層在確認時隱藏其他內容
defineProps<{ busy: boolean }>()
const emit = defineEmits<{ remove: [] }>()
const confirming = defineModel<boolean>('confirming', { default: false })
</script>

<template>
  <div v-if="confirming" class="confirm-row">
    <Button variant="secondary" :disabled="busy" @click="confirming = false">取消</Button>
    <Button variant="danger" :disabled="busy" @click="emit('remove')">確定移除</Button>
  </div>
  <Button v-else variant="danger" :disabled="busy" @click="confirming = true">移除這一項</Button>
</template>

<style scoped>
.confirm-row {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}
</style>
