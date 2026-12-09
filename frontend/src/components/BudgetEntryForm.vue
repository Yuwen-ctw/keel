<script setup lang="ts">
import { computed, ref } from 'vue'
import FormActions from './FormActions.vue'
import BudgetEntryFields from './fields/BudgetEntryFields.vue'
import { applyLocked } from '../lib/financeLines'
import type { Category } from '../lib/catalog'
import type { BudgetEntryLine } from '../lib/financeLines'
import { validateLine } from '../lib/items/registry'

const props = defineProps<{
  line: BudgetEntryLine
  budgets: Category[]
  saving?: boolean
  locked?: string[]
  errors?: Record<string, string>
  // 類型已由上層決定時不顯示類型欄
  hideKind?: boolean
}>()
const emit = defineEmits<{
  submit: [line: BudgetEntryLine]
  cancel: []
}>()

const form = ref<BudgetEntryLine>({ ...props.line })
const localErrors = ref<Record<string, string>>({})
const shownErrors = computed(() => ({ ...props.errors, ...localErrors.value }))

function submit() {
  localErrors.value = validateLine('budget_entry', form.value, { accounts: [], locked: props.locked })
  if (Object.keys(localErrors.value).length) return
  const out: BudgetEntryLine = { ...form.value, amount: form.value.amount.trim() }
  emit('submit', applyLocked(out, props.line, props.locked))
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <BudgetEntryFields v-model="form" :budgets="budgets" :hide-kind="hideKind" :locked="locked" :errors="shownErrors" />
    <FormActions :error="shownErrors['']" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
