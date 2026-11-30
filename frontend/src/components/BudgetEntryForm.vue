<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import FormActions from './FormActions.vue'
import { applyLocked, isLocked } from '../lib/financeLines'
import type { Category } from '../lib/catalog'
import type { BudgetEntryLine } from '../lib/financeLines'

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

const form = reactive({
  budget_id: props.line.budget_id,
  kind: props.line.kind as string,
  amount: props.line.amount,
  note: props.line.note,
})
const localErrors = ref<Record<string, string>>({})

const budgetOptions = computed(() =>
  props.budgets.filter((b) => b.status !== 'archived' || b.id === form.budget_id),
)
const currency = computed(() => props.budgets.find((b) => b.id === form.budget_id)?.currency ?? null)

const lk = (name: string) => isLocked(props.locked, name)

function err(name: string): string | undefined {
  return localErrors.value[name] ?? props.errors?.[name]
}

function submit() {
  localErrors.value = {}
  if (!lk('amount') && form.amount.trim() === '') localErrors.value.amount = '請輸入金額'
  if (Object.keys(localErrors.value).length) return
  const out = {
    ...props.line,
    budget_id: form.budget_id,
    kind: form.kind,
    amount: form.amount.trim(),
    note: form.note,
  }
  emit('submit', applyLocked(out, props.line, props.locked))
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <label class="field">
      <span class="lbl">預算</span>
      <select v-model="form.budget_id" name="budget_id" :disabled="lk('budget_id')" :aria-invalid="!!err('budget_id')">
        <option v-for="b in budgetOptions" :key="b.id" :value="b.id">{{ b.name }}</option>
      </select>
      <span v-if="err('budget_id')" class="err" role="alert">{{ err('budget_id') }}</span>
    </label>
    <label v-if="!hideKind" class="field">
      <span class="lbl">類型</span>
      <select v-model="form.kind" name="kind" :disabled="lk('kind')" :aria-invalid="!!err('kind')">
        <option value="allocation">分配</option>
        <option value="withdrawal">提領</option>
        <option value="move">移轉</option>
      </select>
      <span v-if="err('kind')" class="err" role="alert">{{ err('kind') }}</span>
    </label>
    <label class="field">
      <span class="lbl">金額{{ currency ? `（${currency}）` : '' }}</span>
      <input v-model="form.amount" type="text" inputmode="decimal" name="amount" :disabled="lk('amount')" :aria-invalid="!!err('amount')" />
      <span v-if="err('amount')" class="err" role="alert">{{ err('amount') }}</span>
    </label>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="form.note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
    <FormActions :error="err('')" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
