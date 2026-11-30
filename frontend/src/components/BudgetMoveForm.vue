<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import FormActions from './FormActions.vue'
import type { Category } from '../lib/catalog'
import type { BudgetEntryLine } from '../lib/financeLines'

// 預算移轉：從一個預算移出、移入另一個預算，送出移出（負）與移入（正）兩行。
// entries 為還原用的初始內容（移出、移入兩行）。
const props = defineProps<{
  budgets: Category[]
  saving?: boolean
  errors?: Record<string, string>
  entries?: BudgetEntryLine[]
}>()
const emit = defineEmits<{
  submit: [entries: BudgetEntryLine[]]
  cancel: []
}>()

const usable = computed(() => props.budgets.filter((b) => b.status === 'active' && !b.merged_into))

const unsigned = (s: string) => s.replace(/^-/, '')
// 正的十進位數字（可省略整數或小數部分），不含正負號
const POSITIVE = /^(?:\d+(?:\.\d*)?|\.\d+)$/
const amountError = (s: string) => (s === '' ? '請輸入金額' : POSITIVE.test(s) && /[1-9]/.test(s) ? '' : '請輸入大於 0 的數字')
const out0 = props.entries?.[0]
const in0 = props.entries?.[1]
const form = reactive({
  from: out0?.budget_id ?? usable.value[0]?.id ?? '',
  to: in0?.budget_id ?? usable.value[1]?.id ?? '',
  amount_from: out0 ? unsigned(out0.amount) : '',
  amount_to: in0?.amount ?? '',
  note: out0?.note ?? '',
})
const localErrors = ref<Record<string, string>>({})

function options(selected: string): Category[] {
  return props.budgets.filter((b) => (b.status === 'active' && !b.merged_into) || b.id === selected)
}
const currencyOf = (id: string) => props.budgets.find((b) => b.id === id)?.currency ?? 'TWD'
const fromCur = computed(() => currencyOf(form.from))
const toCur = computed(() => currencyOf(form.to))
const sameCurrency = computed(() => fromCur.value === toCur.value)

function err(name: string): string | undefined {
  return localErrors.value[name] ?? props.errors?.[name]
}
// 同幣別只有一個金額欄，移出、移入兩行的金額錯誤都顯示在它下面
const amountErr = computed(() => err('amount') ?? err('amount_from') ?? err('amount_to'))

function submit() {
  localErrors.value = {}
  if (form.from === form.to) localErrors.value.to = '請選擇不同的預算'
  const strip = (s: string) => s.trim().replace(/^\+/, '')
  const amountFrom = strip(form.amount_from)
  const amountTo = sameCurrency.value ? amountFrom : strip(form.amount_to)
  const fromKey = sameCurrency.value ? 'amount' : 'amount_from'
  if (amountError(amountFrom)) localErrors.value[fromKey] = amountError(amountFrom)
  if (!sameCurrency.value && amountError(amountTo)) localErrors.value.amount_to = amountError(amountTo)
  if (Object.keys(localErrors.value).length) return
  emit('submit', [
    { budget_id: form.from, kind: 'move', amount: '-' + amountFrom, note: form.note },
    { budget_id: form.to, kind: 'move', amount: amountTo, note: form.note },
  ])
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <label class="field">
      <span class="lbl">從</span>
      <select v-model="form.from" name="from" :aria-invalid="!!err('from')">
        <option v-for="b in options(form.from)" :key="b.id" :value="b.id">{{ b.name }}</option>
      </select>
      <span v-if="err('from')" class="err" role="alert">{{ err('from') }}</span>
    </label>
    <label class="field">
      <span class="lbl">到</span>
      <select v-model="form.to" name="to" :aria-invalid="!!err('to')">
        <option v-for="b in options(form.to)" :key="b.id" :value="b.id">{{ b.name }}</option>
      </select>
      <span v-if="err('to')" class="err" role="alert">{{ err('to') }}</span>
    </label>
    <label v-if="sameCurrency" class="field">
      <span class="lbl">金額（{{ fromCur }}）</span>
      <input v-model="form.amount_from" type="text" inputmode="decimal" name="amount" :aria-invalid="!!amountErr" />
      <span v-if="amountErr" class="err" role="alert">{{ amountErr }}</span>
    </label>
    <template v-else>
      <label class="field">
        <span class="lbl">移出金額（{{ fromCur }}）</span>
        <input v-model="form.amount_from" type="text" inputmode="decimal" name="amount_from" :aria-invalid="!!err('amount_from')" />
        <span v-if="err('amount_from')" class="err" role="alert">{{ err('amount_from') }}</span>
      </label>
      <label class="field">
        <span class="lbl">移入金額（{{ toCur }}）</span>
        <input v-model="form.amount_to" type="text" inputmode="decimal" name="amount_to" :aria-invalid="!!err('amount_to')" />
        <span v-if="err('amount_to')" class="err" role="alert">{{ err('amount_to') }}</span>
      </label>
    </template>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="form.note" type="text" name="note" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
    <FormActions :saving="saving" @cancel="emit('cancel')" />
  </form>
</template>

<style scoped src="./lineForm.css"></style>
