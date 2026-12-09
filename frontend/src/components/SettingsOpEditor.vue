<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ApiError } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import { NUTRIENTS, type FoodInput } from '../lib/diet'
import type { IngredientSource } from '../lib/recipeTotals'
import { catalogCtx } from '../lib/items/ctx'
import { itemDef } from '../lib/items/registry'
import { settingsItem, settingsKind, type SettingsItem } from '../lib/items/settings'
import {
  cleanSettingsOp,
  markEdited,
  routeError,
  sameFood,
  sameSettingsOp,
  settingsOpFieldKeys,
  toFoodInput,
} from '../lib/settingsEdit'
import { makeFoodNameOf, type SettingsOp, type SettingsPayload } from '../lib/settingsOps'
import FoodForm from './FoodForm.vue'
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

// 表單狀態：受控欄位區編輯的設定項目
const item = ref<SettingsItem>(settingsItem(props.payload, props.index))
// 顯示移除確認列時，食品表單隱藏「儲存」
const confirmingRemove = ref(false)
const localErrors = ref<Record<string, string>>({})

// 錯誤；移除請求的錯誤（removed）項次依送出的陣列，換回原本編號且一律視為其他項
const routed = computed(() =>
  props.error ? routeError(props.error, props.index, props.payload, props.removed) : null,
)
const inForm = computed(() => !!routed.value?.field && settingsOpFieldKeys(item.value.op).includes(routed.value.field))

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
const topError = computed(() => (routed.value && !inForm.value ? routed.value.message : ''))
const fieldErrors = computed<Record<string, string>>(() => ({
  ...(inForm.value && routed.value?.field ? { [routed.value.field]: routed.value.message } : {}),
  ...localErrors.value,
}))

// food_create、food_update：以 FoodForm 編輯該項提出的 food
const isFood = orig.op === 'food_create' || orig.op === 'food_update'
const foodInitial: FoodInput | null = isFood ? toFoodInput(orig.food ?? {}) : null
const foodExclude = orig.op === 'food_update' && orig.id ? [orig.id] : []
const foodNameOf = makeFoodNameOf(props.payload)
// 同草稿較前面新增的食品，供料理食材以 ref:<代稱> 引用
const draftFoods: Record<string, IngredientSource & { name: string }> = {}
props.payload.ops.forEach((o, j) => {
  if (j < props.index && o.op === 'food_create' && o.ref && o.food)
    draftFoods[`ref:${o.ref}`] = { ...toFoodInput(o.food), name: o.food.name ?? '' }
})
function submitFood(input: FoodInput) {
  if (props.busy || !foodInitial) return
  if (sameFood(foodInitial, input)) emit('cancel')
  else emit('save', markEdited(orig, input))
}
// FoodForm 上的欄位；units[0].name、ingredients[1].quantity 等歸到該區塊，
// nutrients.<營養素> 顯示在該營養素下方，其餘顯示在上方
const FOOD_FIELDS = ['kind', 'name', 'brand', 'base_amount', 'base_unit', 'units', 'ingredients']
const NUTRIENT_FIELDS = NUTRIENTS.map((n) => `nutrients.${n.key}`)
const foodField = computed(() => {
  const full = routed.value?.field ?? ''
  if (NUTRIENT_FIELDS.includes(full)) return full
  const f = full.split(/[.[]/)[0]
  return FOOD_FIELDS.includes(f) ? f : ''
})
const foodErrors = computed<Record<string, string>>(() =>
  foodField.value && routed.value ? { [foodField.value]: routed.value.message } : {},
)
const foodGeneral = computed(() => (routed.value && !foodField.value ? routed.value.message : ''))

function save() {
  if (props.busy || loadError.value) return
  localErrors.value = itemDef(settingsKind(orig)).validate?.(item.value, catalogCtx({})) ?? {}
  if (Object.keys(localErrors.value).length) return
  const op = cleanSettingsOp(item.value.op, orig)
  if (sameSettingsOp(op, orig)) emit('cancel')
  else emit('save', op)
}
</script>

<template>
  <FoodForm
    v-if="isFood && foodInitial"
    :initial="foodInitial"
    :exclude="foodExclude"
    :busy="busy"
    :errors="foodErrors"
    :general="foodGeneral"
    :draft-foods="draftFoods"
    :name-of="foodNameOf"
    :hide-submit="confirmingRemove"
    @submit="submitFood"
  >
    <template #actions>
      <SettingsOpFooter
        v-model:confirming="confirmingRemove"
        :busy="busy"
        :removable="payload.ops.length > 1"
        @cancel="emit('cancel')"
        @remove="emit('remove')"
      />
    </template>
  </FoodForm>
  <form v-else class="editor" novalidate @submit.prevent="save">
    <p v-if="loadError" class="err top-err" role="alert">
      {{ loadError }}
      <button type="button" class="retry" @click="retryLoad">重試</button>
    </p>
    <p v-if="topError" class="err top-err" role="alert">{{ topError }}</p>

    <SettingsOpFields v-model="item" :errors="fieldErrors" :disabled="busy" />

    <SettingsOpFooter
      :busy="busy"
      :removable="payload.ops.length > 1"
      show-save
      :save-disabled="!!loadError"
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
