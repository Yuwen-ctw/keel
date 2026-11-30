<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import FormActions from './FormActions.vue'
import type { Currency } from '../lib/money'
import { categoryLabel, type Account, type Category } from '../lib/catalog'
import type { IncomeLine } from '../lib/financeLines'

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

const form = reactive({
  amount: props.line.amount,
  currency: (props.line.currency ?? 'TWD') as Currency,
  category_id: props.line.category_id,
  account_id: props.line.account_id ?? '',
  note: props.line.note,
})
const localErrors = ref<Record<string, string>>({})

const categoryOptions = computed(() =>
  props.categories.filter((c) => c.status !== 'archived' || c.id === form.category_id),
)
const accountOptions = computed(() =>
  props.accounts.filter((a) => a.status !== 'closed' || a.id === form.account_id),
)
const selectedAccount = computed(() => props.accounts.find((a) => a.id === form.account_id))
// 選了帳戶就以帳戶幣別為準
const effectiveCurrency = computed(() => (selectedAccount.value?.currency ?? form.currency) as Currency)

function lk(name: string): boolean {
  return props.locked?.includes(name) ?? false
}

function err(name: string): string | undefined {
  return localErrors.value[name] ?? props.errors?.[name]
}

function submit() {
  localErrors.value = {}
  if (form.amount.trim() === '') localErrors.value.amount = '請輸入金額'
  if (Object.keys(localErrors.value).length) return
  const out = {
    ...props.line,
    amount: form.amount.trim(),
    currency: effectiveCurrency.value,
    category_id: form.category_id,
    account_id: form.account_id === '' ? null : form.account_id,
    note: form.note,
  }
  const rec = out as Record<string, unknown>
  for (const k of props.locked ?? []) rec[k] = props.line[k]
  emit('submit', out)
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <label class="field">
      <span class="lbl">金額</span>
      <input v-model="form.amount" type="text" inputmode="decimal" name="amount" :disabled="lk('amount')" :aria-invalid="!!err('amount')" />
      <span v-if="err('amount')" class="err" role="alert">{{ err('amount') }}</span>
    </label>
    <label class="field">
      <span class="lbl">分類</span>
      <select v-model="form.category_id" name="category_id" :disabled="lk('category_id')" :aria-invalid="!!err('category_id')">
        <option v-for="c in categoryOptions" :key="c.id" :value="c.id">{{ categoryLabel(categories, c.id) }}</option>
      </select>
      <span v-if="err('category_id')" class="err" role="alert">{{ err('category_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">入帳帳戶</span>
      <select v-model="form.account_id" name="account_id" :disabled="lk('account_id')" :aria-invalid="!!err('account_id')">
        <option value="">不指定</option>
        <option v-for="a in accountOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
      <span v-if="err('account_id')" class="err" role="alert">{{ err('account_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">幣別</span>
      <select v-if="!selectedAccount" v-model="form.currency" name="currency" :disabled="lk('currency')" :aria-invalid="!!err('currency')">
        <option value="TWD">TWD</option>
        <option value="USD">USD</option>
      </select>
      <input v-else type="text" name="currency" :disabled="lk('currency')" :value="selectedAccount.currency" readonly />
      <span v-if="err('currency')" class="err" role="alert">{{ err('currency') }}</span>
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
