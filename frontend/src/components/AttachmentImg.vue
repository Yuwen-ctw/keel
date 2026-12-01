<script setup lang="ts">
import { onBeforeUnmount, watch } from 'vue'
import { acquireAttachment, releaseAttachment } from '../lib/attachmentUrls'

// 以 Bearer token 取回圖片並顯示；網址由共用快取管理（大圖沿用同一份），卸載時釋放引用
const props = defineProps<{ id: string; size?: number }>()
const emit = defineEmits<{ loaded: []; missing: [] }>()
const { url, failed, missing } = acquireAttachment(props.id)
// 附件已被刪除或不存在（404）時通知一次，例如輸入草稿要移除它；暫時性錯誤只顯示「無法載入」
watch(missing, (m) => m && emit('missing'), { immediate: true })

onBeforeUnmount(() => releaseAttachment(props.id))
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
