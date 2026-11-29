<script setup lang="ts">
import Button from './Button.vue'

// 設定變更修改面板的底部按鈕：取消、移除這一項（含確認列），一般操作另有儲存。
// confirming 為是否顯示移除確認列，讓上層在確認時隱藏其他儲存按鈕
const props = defineProps<{ busy: boolean; removable: boolean; showSave?: boolean; saveDisabled?: boolean }>()
const emit = defineEmits<{ cancel: []; remove: [] }>()

const confirming = defineModel<boolean>('confirming', { default: false })
function remove() {
  if (!props.busy) emit('remove')
}
</script>

<template>
  <div v-if="confirming" class="actions">
    <span class="confirm">移除後無法復原</span>
    <Button variant="secondary" :disabled="busy" @click="confirming = false">取消</Button>
    <Button variant="danger" :disabled="busy" @click="remove">確定移除</Button>
  </div>
  <div v-else class="actions">
    <Button v-if="removable" class="remove" variant="danger" :disabled="busy" @click="confirming = true">移除這一項</Button>
    <Button variant="secondary" :disabled="busy" @click="emit('cancel')">取消</Button>
    <Button v-if="showSave" type="submit" :disabled="busy || saveDisabled">儲存</Button>
  </div>
</template>

<style scoped>
.actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
}
.remove,
.confirm {
  margin-right: auto;
}
</style>
