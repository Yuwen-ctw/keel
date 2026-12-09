<script setup lang="ts">
import { computed, ref } from 'vue'
import FormActions from './FormActions.vue'
import BalanceFields from './fields/BalanceFields.vue'
import { applyLocked, balanceCanDelta, balanceDeltaMode, isLocked } from '../lib/financeLines'
import type { Account } from '../lib/catalog'
import type { BalanceLine } from '../lib/financeLines'
import { validateLine } from '../lib/items/registry'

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

const form = ref<BalanceLine>({ ...props.line })
const localErrors = ref<Record<string, string>>({})
const shownErrors = computed(() => ({ ...props.errors, ...localErrors.value }))

// 增減只限現金帳戶且 delta 未鎖定；否則一律以設定餘額驗證與送出
const deltaMode = computed(() =>
  balanceDeltaMode(
    form.value,
    balanceCanDelta(props.accounts.find((a) => a.id === form.value.account_id)?.type, isLocked(props.locked, 'delta')),
  ),
)

function submit() {
  const checked = deltaMode.value ? form.value : { ...form.value, delta: undefined }
  localErrors.value = validateLine('balance', checked, { accounts: props.accounts, locked: props.locked })
  if (Object.keys(localErrors.value).length) return
  const out: BalanceLine = { ...form.value }
  // 唯讀欄位由後端計算，不送出
  delete out.before
  delete out.prev_amount
  delete out.balance_on
  if (deltaMode.value) {
    out.delta = String(form.value.delta).trim()
    delete (out as Partial<BalanceLine>).amount
  } else {
    out.amount = form.value.amount.trim()
    delete out.delta
  }
  emit('submit', applyLocked(out, props.line, props.locked))
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <BalanceFields v-model="form" :accounts="accounts" :locked="locked" :errors="shownErrors" />
    <FormActions :error="shownErrors['']" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
