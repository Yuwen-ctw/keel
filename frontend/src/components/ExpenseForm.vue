<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import Button from './Button.vue'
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
  [k: string]: unknown
}

const props = defineProps<{
  expense: ExpenseLine
  occurredOn: string
  categories: Category[]
  tags: Category[]
  saving?: boolean
  errors?: Record<string, string>
}>()
const emit = defineEmits<{
  submit: [value: { expense: ExpenseLine; occurred_on: string }]
  cancel: []
}>()

const form = reactive({
  occurred_on: props.occurredOn,
  amount: props.expense.amount,
  currency: (props.expense.currency ?? 'TWD') as Currency,
  merchant: props.expense.merchant,
  item: props.expense.item,
  note: props.expense.note,
  category_id: props.expense.category_id,
  tag_ids: [...(props.expense.tag_ids ?? [])],
})
const localErrors = ref<Record<string, string>>({})

const options = computed(() => props.categories.filter((c) => c.status !== 'archived' || c.id === form.category_id))
const tagOptions = computed(() => props.tags.filter((t) => t.status !== 'archived' || form.tag_ids.includes(t.id)))

function err(name: string): string | undefined {
  return localErrors.value[name] ?? props.errors?.[name]
}

function submit() {
  localErrors.value = {}
  if (form.amount.trim() === '') localErrors.value.amount = '請輸入金額'
  if (form.occurred_on.trim() === '') localErrors.value.occurred_on = '請選擇日期'
  if (Object.keys(localErrors.value).length) return
  emit('submit', {
    occurred_on: form.occurred_on,
    expense: {
      ...props.expense,
      amount: form.amount.trim(),
      currency: form.currency,
      merchant: form.merchant,
      item: form.item,
      note: form.note,
      category_id: form.category_id,
      tag_ids: [...form.tag_ids],
    },
  })
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <label class="field">
      <span class="lbl">日期</span>
      <input v-model="form.occurred_on" type="date" name="occurred_on" :aria-invalid="!!err('occurred_on')" />
      <span v-if="err('occurred_on')" class="err" role="alert">{{ err('occurred_on') }}</span>
    </label>
    <label class="field">
      <span class="lbl">金額</span>
      <input v-model="form.amount" type="text" inputmode="decimal" name="amount" :aria-invalid="!!err('amount')" />
      <span v-if="err('amount')" class="err" role="alert">{{ err('amount') }}</span>
    </label>
    <label class="field">
      <span class="lbl">幣別</span>
      <select v-model="form.currency" name="currency" :aria-invalid="!!err('currency')">
        <option value="TWD">TWD</option>
        <option value="USD">USD</option>
      </select>
      <span v-if="err('currency')" class="err" role="alert">{{ err('currency') }}</span>
    </label>
    <label class="field">
      <span class="lbl">店家</span>
      <input v-model="form.merchant" type="text" name="merchant" :aria-invalid="!!err('merchant')" />
      <span v-if="err('merchant')" class="err" role="alert">{{ err('merchant') }}</span>
    </label>
    <label class="field">
      <span class="lbl">品項</span>
      <input v-model="form.item" type="text" name="item" :aria-invalid="!!err('item')" />
      <span v-if="err('item')" class="err" role="alert">{{ err('item') }}</span>
    </label>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="form.note" type="text" name="note" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
    <label class="field">
      <span class="lbl">分類</span>
      <select v-model="form.category_id" name="category_id" :aria-invalid="!!err('category_id')">
        <option v-for="c in options" :key="c.id" :value="c.id">{{ categoryLabel(categories, c.id) }}</option>
      </select>
      <span v-if="err('category_id')" class="err" role="alert">{{ err('category_id') }}</span>
    </label>
    <fieldset v-if="tagOptions.length" class="field tags">
      <legend class="lbl">標籤</legend>
      <label v-for="t in tagOptions" :key="t.id" class="tag">
        <input v-model="form.tag_ids" type="checkbox" :value="t.id" />
        <span>{{ t.name }}</span>
      </label>
      <span v-if="err('tag_ids')" class="err" role="alert">{{ err('tag_ids') }}</span>
    </fieldset>
    <p v-if="err('')" class="err" role="alert">{{ err('') }}</p>
    <div class="actions">
      <Button variant="secondary" @click="emit('cancel')">取消</Button>
      <Button type="submit" :disabled="saving">儲存</Button>
    </div>
  </form>
</template>

<style scoped>
.form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.field {
  display: flex;
  flex-direction: column;
  gap: 6px;
  border: 0;
  padding: 0;
  margin: 0;
}
.lbl {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-muted);
}
input[type='text'],
input[type='date'],
select {
  min-height: var(--tap);
  padding: 0 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  background: var(--bg);
  color: var(--text);
  font: inherit;
}
input[aria-invalid='true'],
select[aria-invalid='true'] {
  border-color: var(--danger);
}
.err {
  color: var(--danger);
  font-size: 13px;
}
.tags {
  flex-direction: row;
  flex-wrap: wrap;
  gap: 8px;
}
.tags .lbl {
  width: 100%;
}
.tag {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: var(--tap);
  padding: 0 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-pill);
}
.tag input {
  width: 20px;
  height: 20px;
}
.actions {
  display: flex;
  gap: 10px;
  justify-content: flex-end;
}
</style>
