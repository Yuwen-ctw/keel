<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import FormActions from './FormActions.vue'
import { applyLocked, isLocked } from '../lib/financeLines'
import type { Currency } from '../lib/money'
import { categoryLabel, type Category } from '../lib/catalog'

export interface ExpenseLine {
  amount: string
  currency?: Currency
  merchant: string
  item: string
  note: string
  category_id: string
  tag_ids: string[]
  budget_override_id?: string | null
  [k: string]: unknown
}

const props = withDefaults(
  defineProps<{
    expense: ExpenseLine
    categories: Category[]
    tags: Category[]
    budgets?: Category[]
    // 預算清單是否已載入；載入前不依清單清除已指定的預算
    budgetsLoaded?: boolean
    saving?: boolean
    locked?: string[]
    errors?: Record<string, string>
  }>(),
  { budgets: () => [], budgetsLoaded: true },
)
const emit = defineEmits<{
  submit: [line: ExpenseLine]
  cancel: []
}>()

const form = reactive({
  amount: props.expense.amount,
  currency: (props.expense.currency ?? 'TWD') as Currency,
  merchant: props.expense.merchant,
  item: props.expense.item,
  note: props.expense.note,
  category_id: props.expense.category_id,
  tag_ids: [...(props.expense.tag_ids ?? [])],
  budget_override_id: props.expense.budget_override_id ?? '',
})
const localErrors = ref<Record<string, string>>({})

const options = computed(() => props.categories.filter((c) => c.status !== 'archived' || c.id === form.category_id))
const tagOptions = computed(() => props.tags.filter((t) => t.status !== 'archived' || form.tag_ids.includes(t.id)))
// 預算只列與支出同幣別、啟用中的預算；原本指定的預算即使已封存也保留
const originalBudget = props.expense.budget_override_id ?? ''
const budgetOptions = computed(() =>
  props.budgets.filter(
    (b) =>
      (b.currency ?? 'TWD') === form.currency &&
      ((b.status === 'active' && !b.merged_into) || b.id === originalBudget),
  ),
)
// 幣別改變或預算清單載入完成時，已指定但不在可選清單內的預算才清除
watch(
  () => [form.currency, props.budgetsLoaded] as const,
  () => {
    if (!props.budgetsLoaded) return
    if (form.budget_override_id && !budgetOptions.value.some((b) => b.id === form.budget_override_id))
      form.budget_override_id = ''
  },
)

const lk = (name: string) => isLocked(props.locked, name)

function err(name: string): string | undefined {
  return localErrors.value[name] ?? props.errors?.[name]
}

function submit() {
  localErrors.value = {}
  if (!lk('amount') && form.amount.trim() === '') localErrors.value.amount = '請輸入金額'
  if (Object.keys(localErrors.value).length) return
  const out = {
    ...props.expense,
    amount: form.amount.trim(),
    currency: form.currency,
    merchant: form.merchant,
    item: form.item,
    note: form.note,
    category_id: form.category_id,
    tag_ids: [...form.tag_ids],
    budget_override_id: form.budget_override_id || null,
  }
  emit('submit', applyLocked(out, props.expense, props.locked))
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
      <span class="lbl">幣別</span>
      <select v-model="form.currency" name="currency" :disabled="lk('currency')" :aria-invalid="!!err('currency')">
        <option value="TWD">TWD</option>
        <option value="USD">USD</option>
      </select>
      <span v-if="err('currency')" class="err" role="alert">{{ err('currency') }}</span>
    </label>
    <label class="field">
      <span class="lbl">店家</span>
      <input v-model="form.merchant" type="text" name="merchant" :disabled="lk('merchant')" :aria-invalid="!!err('merchant')" />
      <span v-if="err('merchant')" class="err" role="alert">{{ err('merchant') }}</span>
    </label>
    <label class="field">
      <span class="lbl">品項</span>
      <input v-model="form.item" type="text" name="item" :disabled="lk('item')" :aria-invalid="!!err('item')" />
      <span v-if="err('item')" class="err" role="alert">{{ err('item') }}</span>
    </label>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="form.note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
    <label class="field">
      <span class="lbl">分類</span>
      <select v-model="form.category_id" name="category_id" :disabled="lk('category_id')" :aria-invalid="!!err('category_id')">
        <option v-for="c in options" :key="c.id" :value="c.id">{{ categoryLabel(categories, c.id) }}</option>
      </select>
      <span v-if="err('category_id')" class="err" role="alert">{{ err('category_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">預算</span>
      <select v-model="form.budget_override_id" name="budget_override_id" :disabled="lk('budget_override_id')" :aria-invalid="!!err('budget_override_id')">
        <option value="">依分類規則</option>
        <option v-for="b in budgetOptions" :key="b.id" :value="b.id">{{ categoryLabel(budgets, b.id) }}</option>
      </select>
      <span v-if="err('budget_override_id')" class="err" role="alert">{{ err('budget_override_id') }}</span>
    </label>
    <fieldset v-if="tagOptions.length" class="field tags">
      <legend class="lbl">標籤</legend>
      <label v-for="t in tagOptions" :key="t.id" class="tag">
        <input v-model="form.tag_ids" type="checkbox" :value="t.id" :disabled="lk('tag_ids')" />
        <span>{{ t.name }}</span>
      </label>
      <span v-if="err('tag_ids')" class="err" role="alert">{{ err('tag_ids') }}</span>
    </fieldset>
    <slot name="fields" :amount="form.amount" :currency="form.currency" />
    <FormActions :error="err('')" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
