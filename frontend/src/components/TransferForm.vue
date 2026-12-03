<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import FormActions from './FormActions.vue'
import { applyLocked, isLocked } from '../lib/financeLines'
import type { Account } from '../lib/catalog'
import type { TransferLine } from '../lib/financeLines'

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

const form = reactive({
  from_account_id: props.line.from_account_id,
  to_account_id: props.line.to_account_id,
  amount_from: props.line.amount_from,
  amount_to: props.line.amount_to,
  fx_rate: props.line.fx_rate ?? '',
  note: props.line.note,
})
const localErrors = ref<Record<string, string>>({})

const fromOptions = computed(() => {
  if (!props.sameCurrency)
    return props.accounts.filter((a) => a.status !== 'closed' || a.id === form.from_account_id)
  // 同幣別限定時只列有同幣別夥伴的帳戶，避免選了之後轉入選單是空的
  const open = props.accounts.filter((a) => a.status !== 'closed')
  return open.filter((a) => open.some((b) => b.id !== a.id && b.currency === a.currency))
})
const toOptions = computed(() => {
  const open = props.accounts.filter((a) => a.status !== 'closed' || a.id === form.to_account_id)
  if (!props.sameCurrency) return open
  const cur = currencyOf(form.from_account_id)
  return open.filter((a) => a.currency === cur && a.id !== form.from_account_id)
})
function currencyOf(id: string): string | undefined {
  return props.accounts.find((a) => a.id === id)?.currency
}
const fromCurrency = computed(() => currencyOf(form.from_account_id))
const toCurrency = computed(() => currencyOf(form.to_account_id))
const crossCurrency = computed(
  () => !!fromCurrency.value && !!toCurrency.value && fromCurrency.value !== toCurrency.value,
)

// 同幣別限定時，轉入帳戶不在可選清單（轉出帳戶改變，或還原的帳戶已關閉）就換成第一個可選的帳戶
watch(
  () => form.from_account_id,
  () => {
    if (props.sameCurrency && !toOptions.value.some((a) => a.id === form.to_account_id))
      form.to_account_id = toOptions.value[0]?.id ?? ''
  },
  { immediate: true },
)

// 由同幣別改為跨幣別時，清掉沿用的轉入金額與匯率
watch(crossCurrency, (now, was) => {
  if (now && !was) {
    form.amount_to = ''
    form.fx_rate = ''
  }
})

const lk = (name: string) => isLocked(props.locked, name)

function err(name: string): string | undefined {
  return localErrors.value[name] ?? props.errors?.[name]
}

function submit() {
  localErrors.value = {}
  if (!lk('to_account_id') && form.to_account_id === '') localErrors.value.to_account_id = '請選擇轉入帳戶'
  if (!lk('amount_from') && form.amount_from.trim() === '') localErrors.value.amount_from = '請輸入金額'
  if (crossCurrency.value && !lk('amount_to') && form.amount_to.trim() === '') localErrors.value.amount_to = '請輸入轉入金額'
  if (Object.keys(localErrors.value).length) return
  const amountFrom = form.amount_from.trim()
  const out = {
    ...props.line,
    from_account_id: form.from_account_id,
    to_account_id: form.to_account_id,
    amount_from: amountFrom,
    // 同幣別時轉入金額等於轉出金額、不帶匯率
    amount_to: crossCurrency.value ? form.amount_to.trim() : amountFrom,
    fx_rate: crossCurrency.value && form.fx_rate.trim() !== '' ? form.fx_rate.trim() : null,
    note: form.note,
  }
  emit('submit', applyLocked(out, props.line, props.locked))
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <label class="field">
      <span class="lbl">轉出帳戶</span>
      <select v-model="form.from_account_id" name="from_account_id" :disabled="lk('from_account_id') || saving" :aria-invalid="!!err('from_account_id')">
        <option v-for="a in fromOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
      <span v-if="err('from_account_id')" class="err" role="alert">{{ err('from_account_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">轉入帳戶</span>
      <select v-model="form.to_account_id" name="to_account_id" :disabled="lk('to_account_id') || saving" :aria-invalid="!!err('to_account_id')">
        <option v-for="a in toOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
      <span v-if="err('to_account_id')" class="err" role="alert">{{ err('to_account_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">轉出金額{{ fromCurrency ? `（${fromCurrency}）` : '' }}</span>
      <input
        v-model="form.amount_from"
        type="text"
        inputmode="decimal"
        name="amount_from"
        :disabled="lk('amount_from') || saving"
        :aria-invalid="!!err('amount_from')"
      />
      <span v-if="err('amount_from')" class="err" role="alert">{{ err('amount_from') }}</span>
    </label>
    <template v-if="crossCurrency">
      <label class="field">
        <span class="lbl">轉入金額（{{ toCurrency }}）</span>
        <input
          v-model="form.amount_to"
          type="text"
          inputmode="decimal"
          name="amount_to"
          :disabled="lk('amount_to') || saving"
          :aria-invalid="!!err('amount_to')"
        />
        <span v-if="err('amount_to')" class="err" role="alert">{{ err('amount_to') }}</span>
      </label>
      <label class="field">
        <span class="lbl">匯率</span>
        <input v-model="form.fx_rate" type="text" inputmode="decimal" name="fx_rate" :disabled="lk('fx_rate') || saving" :aria-invalid="!!err('fx_rate')" />
        <span v-if="err('fx_rate')" class="err" role="alert">{{ err('fx_rate') }}</span>
      </label>
    </template>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="form.note" type="text" name="note" :disabled="lk('note') || saving" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
    <FormActions :error="err('')" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
