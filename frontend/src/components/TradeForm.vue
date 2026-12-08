<script setup lang="ts">
import { computed, ref } from 'vue'
import FormActions from './FormActions.vue'
import TradeFields from './fields/TradeFields.vue'
import { applyLocked } from '../lib/financeLines'
import type { Account } from '../lib/catalog'
import type { TradeLine } from '../lib/financeLines'
import { validateLine } from '../lib/items/ctx'

const props = defineProps<{
  line: TradeLine
  accounts: Account[]
  saving?: boolean
  locked?: string[]
  errors?: Record<string, string>
  // 提供時，代號不在這個帳戶市場的已知標的內就要填名稱與類別（手動新增用）；未提供則不顯示
  isKnown?: (accountId: string, symbol: string) => boolean
}>()
const emit = defineEmits<{
  submit: [line: TradeLine]
  cancel: []
}>()

const form = ref<TradeLine>({ ...props.line })
const localErrors = ref<Record<string, string>>({})
const shownErrors = computed(() => ({ ...props.errors, ...localErrors.value }))

const needsNew = computed(
  () => !!props.isKnown && (form.value.symbol ?? '').trim() !== '' && !props.isKnown(form.value.account_id, form.value.symbol ?? ''),
)

function submit() {
  // 沒提供 isKnown 時不要求名稱與類別
  localErrors.value = validateLine('trade', form.value, { accounts: props.accounts, isKnown: props.isKnown, locked: props.locked })
  if (Object.keys(localErrors.value).length) return
  const out: TradeLine = {
    ...form.value,
    symbol: (form.value.symbol ?? '').trim(),
    quantity: form.value.quantity.trim(),
    price: form.value.price.trim(),
    fee: form.value.fee.trim() || '0',
    tax: form.value.tax.trim() || '0',
  }
  if (props.isKnown) {
    if (needsNew.value) {
      out.name = (form.value.name ?? '').trim()
      out.asset_class = form.value.asset_class ?? ''
    } else {
      delete out.name
      delete out.asset_class
    }
  }
  emit('submit', applyLocked(out, props.line, props.locked))
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <TradeFields v-model="form" :accounts="accounts" :is-known="isKnown" :locked="locked" :errors="shownErrors" />
    <FormActions :error="shownErrors['']" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
