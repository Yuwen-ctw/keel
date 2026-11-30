<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import FormActions from './FormActions.vue'
import { applyLocked, isLocked } from '../lib/financeLines'
import type { Account } from '../lib/catalog'
import type { BalanceLine } from '../lib/financeLines'

const props = defineProps<{
  line: BalanceLine
  accounts: Account[]
  saving?: boolean
  errors?: Record<string, string>
  locked?: string[]
}>()
const emit = defineEmits<{
  submit: [line: BalanceLine]
  cancel: []
}>()

const form = reactive({
  account_id: props.line.account_id,
  amount: props.line.amount,
})
const localErrors = ref<Record<string, string>>({})

const accountOptions = computed(() =>
  props.accounts.filter((a) => a.status !== 'closed' || a.id === form.account_id),
)
const currency = computed(() => props.accounts.find((a) => a.id === form.account_id)?.currency ?? null)

const lk = (name: string) => isLocked(props.locked, name)

function err(name: string): string | undefined {
  return localErrors.value[name] ?? props.errors?.[name]
}

function submit() {
  localErrors.value = {}
  if (!lk('amount') && form.amount.trim() === '') localErrors.value.amount = '請輸入金額'
  if (Object.keys(localErrors.value).length) return
  const out: BalanceLine = {
    ...props.line,
    account_id: form.account_id,
    amount: form.amount.trim(),
  }
  emit('submit', applyLocked(out, props.line, props.locked))
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <label class="field">
      <span class="lbl">帳戶</span>
      <select v-model="form.account_id" name="account_id" :disabled="lk('account_id')" :aria-invalid="!!err('account_id')">
        <option v-for="a in accountOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
      <span v-if="err('account_id')" class="err" role="alert">{{ err('account_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">金額{{ currency ? `（${currency}）` : '' }}</span>
      <input
        v-model="form.amount"
        type="text"
        inputmode="decimal"
        name="amount"
        :disabled="lk('amount')"
        :aria-invalid="!!err('amount')"
      />
      <span v-if="err('amount')" class="err" role="alert">{{ err('amount') }}</span>
    </label>
    <FormActions :error="err('')" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
