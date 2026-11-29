<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { apiBlob } from '../lib/api'

// 以 Bearer token 取回圖片再轉成 blob: URL 顯示；卸載時釋放
const props = defineProps<{ id: string; size?: number }>()
const url = ref<string | null>(null)
const emit = defineEmits<{ loaded: [] }>()
const failed = ref(false)
let disposed = false

onMounted(async () => {
  try {
    const blob = await apiBlob(`/v1/attachments/${props.id}`)
    const u = URL.createObjectURL(blob)
    if (disposed) URL.revokeObjectURL(u)
    else url.value = u
  } catch {
    failed.value = true
  }
})
onBeforeUnmount(() => {
  disposed = true
  if (url.value) URL.revokeObjectURL(url.value)
})
</script>

<template>
  <img v-if="url" class="thumb" :src="url" alt="附件圖片" @load="emit('loaded')" :style="{ '--size': (size ?? 72) + 'px' }" />
  <span v-else class="thumb ph" :style="{ '--size': (size ?? 72) + 'px' }">{{ failed ? '無法載入' : '' }}</span>
</template>

<style scoped>
.thumb {
  width: var(--size);
  height: var(--size);
  object-fit: cover;
  border-radius: var(--radius-control);
  border: 1px solid var(--border);
  background: var(--bg-subtle);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  font-size: var(--fs-xs);
  color: var(--text-muted);
}
</style>
