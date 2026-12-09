<script setup lang="ts">
import { computed, ref } from 'vue'
import FormActions from './FormActions.vue'
import IncomeFields from './fields/IncomeFields.vue'
import { applyLocked } from '../lib/financeLines'
import type { Currency } from '../lib/money'
import type { Account, Category } from '../lib/catalog'
import type { IncomeLine } from '../lib/financeLines'
import { validateLine } from '../lib/items/registry'

const props = defineProps<{
  line: IncomeLine
  categories: Category[]
  accounts: Account[]
  saving?: boolean
  locked?: string[]
  errors?: Record<string, string>
}>()
const emit = defineEmits<{
  submit: [line: IncomeLine]
  cancel: []
}>()

// 幣別以選定帳戶為準，由欄位區修正（開啟時、換帳戶或帳戶清單晚到）
const form = ref<IncomeLine>({
  ...props.line,
  currency: (props.line.currency ?? 'TWD') as Currency,
  account_id: props.line.account_id ?? null,
})
const localErrors = ref<Record<string, string>>({})
const shownErrors = computed(() => ({ ...props.errors, ...localErrors.value }))

function submit() {
  localErrors.value = validateLine('income', form.value, { accounts: props.accounts, locked: props.locked })
  if (Object.keys(localErrors.value).length) return
  const out: IncomeLine = {
    ...form.value,
    amount: form.value.amount.trim(),
    account_id: form.value.account_id || null,
  }
  emit('submit', applyLocked(out, props.line, props.locked))
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <IncomeFields v-model="form" :categories="categories" :accounts="accounts" :locked="locked" :errors="shownErrors" />
    <FormActions :error="shownErrors['']" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
