<script setup lang="ts">
import { computed, ref } from 'vue'
import FormActions from './FormActions.vue'
import ExpenseFields from './fields/ExpenseFields.vue'
import { applyLocked } from '../lib/financeLines'
import type { Currency } from '../lib/money'
import type { Category } from '../lib/catalog'
import { validateLine } from '../lib/items/registry'

export interface ExpenseLine {
  amount: string
  currency?: Currency
  merchant: string
  item: string
  note: string
  category_id: string
  tag_ids: string[]
  budget_override_id?: string | null
  [k: string]: unknown
}

const props = withDefaults(
  defineProps<{
    expense: ExpenseLine
    categories: Category[]
    tags: Category[]
    budgets?: Category[]
    // 預算清單是否已載入；載入前不依清單清除已指定的預算
    budgetsLoaded?: boolean
    saving?: boolean
    locked?: string[]
    errors?: Record<string, string>
  }>(),
  { budgets: () => [], budgetsLoaded: true },
)
const emit = defineEmits<{
  submit: [line: ExpenseLine]
  cancel: []
}>()

const form = ref<ExpenseLine>({
  ...props.expense,
  currency: (props.expense.currency ?? 'TWD') as Currency,
  tag_ids: [...(props.expense.tag_ids ?? [])],
  budget_override_id: props.expense.budget_override_id ?? null,
})
const localErrors = ref<Record<string, string>>({})
const shownErrors = computed(() => ({ ...props.errors, ...localErrors.value }))

function submit() {
  localErrors.value = validateLine('expense', form.value, { accounts: [], locked: props.locked })
  if (Object.keys(localErrors.value).length) return
  const out: ExpenseLine = {
    ...form.value,
    amount: form.value.amount.trim(),
    currency: form.value.currency ?? 'TWD',
    tag_ids: [...form.value.tag_ids],
    budget_override_id: form.value.budget_override_id || null,
  }
  emit('submit', applyLocked(out, props.expense, props.locked))
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <ExpenseFields
      v-model="form"
      :categories="categories"
      :tags="tags"
      :budgets="budgets"
      :budgets-loaded="budgetsLoaded"
      :locked="locked"
      :errors="shownErrors"
    />
    <slot name="fields" :amount="form.amount" :currency="form.currency ?? 'TWD'" />
    <FormActions :error="shownErrors['']" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
