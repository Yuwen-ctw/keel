<script setup lang="ts">
import { computed, ref } from 'vue'
import FormActions from './FormActions.vue'
import TransferFields, { normalizeTransferTo } from './fields/TransferFields.vue'
import { applyLocked } from '../lib/financeLines'
import type { Account } from '../lib/catalog'
import type { TransferLine } from '../lib/financeLines'
import { validateLine } from '../lib/items/ctx'

const props = defineProps<{
  line: TransferLine
  accounts: Account[]
  saving?: boolean
  locked?: string[]
  errors?: Record<string, string>
  // 只允許同幣別轉移：轉入選單只列與轉出帳戶同幣別、且不是轉出帳戶的帳戶（手動新增用）
  sameCurrency?: boolean
}>()
const emit = defineEmits<{
  submit: [line: TransferLine]
  cancel: []
}>()

// 同幣別限定時，初始轉入帳戶已不可選就先換成第一個可選的帳戶
const form = ref<TransferLine>(normalizeTransferTo(props.accounts, { ...props.line, fx_rate: props.line.fx_rate ?? null }, props.sameCurrency))
const localErrors = ref<Record<string, string>>({})
const shownErrors = computed(() => ({ ...props.errors, ...localErrors.value }))

function submit() {
  localErrors.value = validateLine('transfer', form.value, { accounts: props.accounts, locked: props.locked })
  if (Object.keys(localErrors.value).length) return
  const currencyOf = (id: string) => props.accounts.find((a) => a.id === id)?.currency
  const from = currencyOf(form.value.from_account_id)
  const to = currencyOf(form.value.to_account_id)
  const cross = !!from && !!to && from !== to
  const amountFrom = form.value.amount_from.trim()
  const fx = (form.value.fx_rate ?? '').trim()
  const out: TransferLine = {
    ...form.value,
    amount_from: amountFrom,
    // 同幣別時轉入金額等於轉出金額、不帶匯率
    amount_to: cross ? form.value.amount_to.trim() : amountFrom,
    fx_rate: cross && fx !== '' ? fx : null,
  }
  emit('submit', applyLocked(out, props.line, props.locked))
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <TransferFields
      v-model="form"
      :accounts="accounts"
      :same-currency="sameCurrency"
      :locked="locked"
      :disabled="saving"
      :errors="shownErrors"
    />
    <FormActions :error="shownErrors['']" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
