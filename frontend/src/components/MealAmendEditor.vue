<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ApiError } from '../lib/api'
import { routeItemError } from '../lib/itemErrors'
import type { DietAmendment, DietEntry } from '../lib/events'
import Button from './Button.vue'
import MealForm from './MealForm.vue'
import RemoveItemConfirm from './RemoveItemConfirm.vue'

// 飲食修改提案的一項：修改項目顯示表單；作廢項目與沒有預覽的項目（無法套用提案）只能取消或移除，避免以不完整的內容覆蓋原本的 set
const props = defineProps<{
  amendment: DietAmendment
  count: number
  index: number
  busy: boolean
  error: ApiError | null
  // error 來自移除這一項的請求
  removed: boolean
  describe: (j: number) => string | null
}>()
const emit = defineEmits<{ save: [set: Record<string, unknown>]; remove: []; cancel: [] }>()

// 確認移除時以確認列取代表單；表單只是隱藏，取消後保留已輸入的內容
const confirming = ref(false)

const routed = computed(() =>
  props.error ? routeItemError(props.error, 'amendments', props.index, props.removed, props.describe) : null,
)
// 欄位為 set.<欄位> 的錯誤交給表單顯示在欄位下，其餘顯示在面板上方
const formError = computed(() => (routed.value?.field?.startsWith('set.') ? routed.value : null))
const topError = computed(() => (routed.value && !formError.value ? routed.value.message : ''))

const voidName = computed(() => (props.amendment.current ?? props.amendment.preview)?.name ?? '飲食紀錄')
const asEntry = (s: DietAmendment['current']) => s as unknown as DietEntry
</script>

<template>
  <div class="editor">
    <p v-if="topError" class="err" role="alert">{{ topError }}</p>
    <RemoveItemConfirm v-if="confirming" :confirming="true" :busy="busy" @update:confirming="confirming = $event" @remove="emit('remove')" />
    <template v-if="amendment.void || !amendment.preview">
      <template v-if="!confirming">
        <del v-if="amendment.void" class="summary">{{ voidName }}</del>
        <span v-else class="summary">{{ voidName }}</span>
        <div class="actions">
          <Button variant="secondary" :disabled="busy" @click="emit('cancel')">取消</Button>
          <RemoveItemConfirm v-if="count > 1" v-model:confirming="confirming" :busy="busy" />
        </div>
      </template>
    </template>
    <div v-else v-show="!confirming">
      <MealForm
        mode="amendment"
        :entry="asEntry(amendment.preview)"
        :current="asEntry(amendment.current)"
        :original-set="amendment.set"
        :busy="busy"
        :error="formError"
        @submit-set="emit('save', $event)"
        @cancel="emit('cancel')"
      >
        <template #extra><RemoveItemConfirm v-if="count > 1 && !confirming" v-model:confirming="confirming" :busy="busy" /></template>
      </MealForm>
    </div>
  </div>
</template>

<style scoped>
.editor {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.err {
  color: var(--danger);
  font-size: var(--fs-md);
  margin: 0;
}
.summary {
  color: var(--text-muted);
}
.actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}
</style>
