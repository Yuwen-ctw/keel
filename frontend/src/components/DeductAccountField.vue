<script setup lang="ts">
import { computed, watch } from 'vue'
import type { Account } from '../lib/catalog'
import { formatMoney, negateMoney, sumMoney, type Currency } from '../lib/money'

const props = defineProps<{
  modelValue: string | null
  accounts: Account[]
  currency: string
  amount: string
  // /v1/reports/accounts 的結果；null 為載入中，as_of 為空代表從未更新餘額
  balances: { account_id: string; amount: string; as_of?: string }[] | null
  disabled?: boolean
  error?: string
}>()
const emit = defineEmits<{ 'update:modelValue': [id: string | null] }>()

const options = computed(() =>
  props.accounts.filter((a) => a.type === 'cash' && a.status === 'active' && a.currency === props.currency),
)

// 幣別改變後已選帳戶不再符合時清空
watch(
  () => props.currency,
  () => {
    if (props.modelValue && !options.value.some((a) => a.id === props.modelValue)) emit('update:modelValue', null)
  },
)

const NUMBER = /^[+-]?\d+(\.\d+)?$/
const preview = computed(() => {
  const acc = options.value.find((a) => a.id === props.modelValue)
  const amount = props.amount.trim()
  if (!acc || props.balances === null || !NUMBER.test(amount)) return null
  const cur = acc.currency as Currency
  const row = props.balances.find((b) => b.account_id === acc.id)
  const hasBalance = !!row && row.as_of !== ''
  const before = hasBalance ? row.amount : '0'
  const after = sumMoney([before, negateMoney(amount)])
  const fmt = (s: string) => formatMoney(s, { currency: cur })
  return {
    text: `${acc.name} ${hasBalance ? fmt(before) : '無'} → ${fmt(after)}`,
    neg: after.startsWith('-'),
  }
})

function pick(e: Event) {
  emit('update:modelValue', (e.target as HTMLSelectElement).value || null)
}
</script>

<template>
  <label class="field">
    <span class="lbl">扣款帳戶</span>
    <select name="deduct_account" :value="modelValue ?? ''" :disabled="disabled" :aria-invalid="!!error" @change="pick">
      <option value="">不扣款</option>
      <option v-for="a in options" :key="a.id" :value="a.id">{{ a.name }}</option>
    </select>
    <span v-if="preview" class="preview" :class="{ neg: preview.neg }">{{ preview.text }}</span>
    <span v-if="error" class="err" role="alert">{{ error }}</span>
  </label>
</template>

<style scoped src="./lineForm.css"></style>
<style scoped>
.preview {
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.preview.neg {
  color: var(--danger);
}
</style>
