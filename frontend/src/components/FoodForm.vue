<script setup lang="ts">
import { ref } from 'vue'
import type { FoodInput } from '../lib/diet'
import { foodFormValue, foodInputFromForm, type FoodFormValue } from '../lib/foodForm'
import type { IngredientSource } from '../lib/recipeTotals'
import Button from './Button.vue'
import FoodFields from './fields/FoodFields.vue'

// 食品表單外框：欄位在 FoodFields，這裡保存表單值、顯示一般錯誤與「儲存」
const props = defineProps<{
  initial: FoodInput
  exclude?: string[]
  busy?: boolean
  errors?: Record<string, string>
  general?: string
  // 同草稿新增的食品，鍵為 'ref:<代稱>'
  draftFoods?: Record<string, IngredientSource & { name: string }>
  // 讀不到食品（404）時的名稱
  nameOf?: (foodId: string) => string
  // 隱藏「儲存」（例如 actions 顯示確認列時）
  hideSubmit?: boolean
}>()
const emit = defineEmits<{ submit: [input: FoodInput] }>()

// initial 只在掛載時讀一次；呼叫端要重設表單請以 :key 重新掛載
const form = ref<FoodFormValue>(foodFormValue(props.initial))
// 食材讀取中或讀取失敗時不可儲存
const blocked = ref(false)

function submit() {
  if (props.busy || blocked.value) return
  emit('submit', foodInputFromForm(form.value))
}
</script>

<template>
  <form class="st-form" novalidate @submit.prevent="submit">
    <p v-if="general" class="st-err" role="alert">{{ general }}</p>
    <FoodFields
      v-model="form"
      :errors="errors"
      :disabled="busy"
      :exclude="exclude"
      :draft-foods="draftFoods"
      :name-of="nameOf"
      @blocked="blocked = $event"
    >
      <template #meta><slot name="meta" /></template>
    </FoodFields>
    <Button v-if="!hideSubmit" type="submit" variant="primary" block :disabled="busy || blocked">儲存</Button>
    <slot name="actions" />
  </form>
</template>
