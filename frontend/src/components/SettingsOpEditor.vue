<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ApiError } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import { catalogCtx } from '../lib/items/ctx'
import { itemDef } from '../lib/items/registry'
import { settingsItem, settingsKind, type SettingsItem } from '../lib/items/settings'
import { foodErrorField, routeError, settingsOpFieldKeys, settingsOpResult } from '../lib/settingsEdit'
import type { SettingsOp, SettingsPayload } from '../lib/settingsOps'
import SettingsOpFooter from './SettingsOpFooter.vue'
import SettingsOpFields from './fields/SettingsOpFields.vue'

const props = defineProps<{
  payload: SettingsPayload
  index: number
  busy: boolean
  error: ApiError | null
  // error 來自移除這一項的請求
  removed?: boolean
}>()
const emit = defineEmits<{ save: [op: SettingsOp]; remove: []; cancel: [] }>()

const orig = props.payload.ops[props.index]
const isFood = orig.op === 'food_create' || orig.op === 'food_update'

// 表單狀態：受控欄位區編輯的設定項目
const item = ref<SettingsItem>(settingsItem(props.payload, props.index))
const localErrors = ref<Record<string, string>>({})
// 食品的食材讀取中或讀取失敗時不可儲存
const blocked = ref(false)

// 錯誤；移除請求的錯誤（removed）項次依送出的陣列，換回原本編號且一律視為其他項
const routed = computed(() =>
  props.error ? routeError(props.error, props.index, props.payload, props.removed) : null,
)
// 本項錯誤顯示在欄位下方的欄位鍵；不在表單上的為空字串（顯示在上方）
const errorField = computed(() => {
  const f = routed.value?.field
  if (!f) return ''
  if (isFood) return foodErrorField(f)
  return settingsOpFieldKeys(item.value.op).includes(f) ? f : ''
})

// 此操作需要的分類清單；讀取失敗時上方顯示錯誤與重試，並停用儲存
type CatKind = 'expense' | 'income' | 'budget' | 'tag'
const NEEDS: Record<string, CatKind[]> = {
  category_create: ['expense', 'income', 'budget', 'tag'],
  category_merge: ['expense', 'income', 'budget', 'tag'],
  category_archive: ['expense', 'income', 'budget', 'tag'],
  budget_rule_create: ['expense', 'budget'],
}
const catalog = useCatalog()
const failedLists = computed(() => (NEEDS[orig.op] ?? []).map((k) => catalog[k]).filter((r) => r.error.value))
const loadError = computed(() => failedLists.value[0]?.error.value?.message ?? '')
function retryLoad() {
  for (const r of failedLists.value) void r.reload()
}
const topError = computed(() => (routed.value && !errorField.value ? routed.value.message : ''))
const fieldErrors = computed<Record<string, string>>(() => ({
  ...(routed.value && errorField.value ? { [errorField.value]: routed.value.message } : {}),
  ...localErrors.value,
}))

function save() {
  if (props.busy || loadError.value || blocked.value) return
  localErrors.value = itemDef(settingsKind(orig)).validate?.(item.value, catalogCtx({})) ?? {}
  if (Object.keys(localErrors.value).length) return
  const op = settingsOpResult(item.value.op, orig)
  if (op) emit('save', op)
  else emit('cancel')
}
</script>

<template>
  <form class="editor" novalidate @submit.prevent="save">
    <p v-if="loadError" class="err top-err" role="alert">
      {{ loadError }}
      <button type="button" class="retry" @click="retryLoad">重試</button>
    </p>
    <p v-if="topError" class="err top-err" role="alert">{{ topError }}</p>

    <SettingsOpFields v-model="item" :errors="fieldErrors" :disabled="busy" @blocked="blocked = $event" />

    <SettingsOpFooter
      :busy="busy"
      :removable="payload.ops.length > 1"
      show-save
      :save-disabled="!!loadError || blocked"
      @cancel="emit('cancel')"
      @remove="emit('remove')"
    />
  </form>
</template>

<style scoped>
.editor {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.err {
  margin: 0;
  color: var(--danger);
  font-size: var(--fs-md);
}
.retry {
  margin-left: 8px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  cursor: pointer;
}
</style>
