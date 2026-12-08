<script setup lang="ts">
import { computed, watch } from 'vue'
import { categoryLabel, useCatalog, type Category } from '../../lib/catalog'
import { isLocked } from '../../lib/financeLines'
import type { Currency } from '../../lib/money'
import type { ExpenseLine } from '../ExpenseForm.vue'
import { useFieldModel } from './useFieldModel'

// 受控欄位區：不保存自己的狀態，每次輸入都送出新物件。
// 目錄預設取自 useCatalog；外框表單可傳入同名 props 覆寫
const props = withDefaults(defineProps<{
  modelValue: ExpenseLine
  errors?: Record<string, string>
  locked?: string[]
  disabled?: boolean
  original?: Partial<ExpenseLine>
  categories?: Category[]
  tags?: Category[]
  budgets?: Category[]
  // 預算清單是否已載入；載入前不依清單清除已指定的預算
  budgetsLoaded?: boolean
}>(), { budgetsLoaded: undefined })
const emit = defineEmits<{ 'update:modelValue': [ExpenseLine] }>()

// 目錄來源只在 setup 決定一次：這幾個目錄 props 不可在 undefined 與有值之間切換
const catalog = props.categories && props.tags && props.budgets ? null : useCatalog()
const categories = computed(() => props.categories ?? catalog?.expense.data.value ?? [])
const tags = computed(() => props.tags ?? catalog?.tag.data.value ?? [])
const budgets = computed(() => props.budgets ?? catalog?.budget.data.value ?? [])
const budgetsLoaded = computed(() => props.budgetsLoaded ?? (props.budgets ? true : catalog?.budget.data.value != null))

const { set, bind } = useFieldModel(props, (x) => emit('update:modelValue', x))
const amount = bind('amount')
const merchant = bind('merchant')
const item = bind('item')
const note = bind('note')
const categoryId = bind('category_id')
const currencyModel = bind('currency', (c) => (c ?? 'TWD') as Currency)
const budgetModel = bind('budget_override_id', (b) => b ?? '', (b) => b || null)
const tagModel = bind('tag_ids', (t) => t ?? [], (t) => [...t])

const currency = computed(() => currencyModel.value)
const lk = (name: string) => isLocked(props.locked, name) || !!props.disabled
const err = (name: string) => props.errors?.[name]

const options = computed(() => categories.value.filter((c) => c.status !== 'archived' || c.id === categoryId.value))
const tagOptions = computed(() => tags.value.filter((t) => t.status !== 'archived' || tagModel.value.includes(t.id)))
// 預算只列與支出同幣別、啟用中的預算；原本指定的預算即使已封存也保留
const originalBudget = props.modelValue.budget_override_id ?? ''
const budgetOptions = computed(() =>
  budgets.value.filter(
    (b) =>
      (b.currency ?? 'TWD') === currency.value &&
      ((b.status === 'active' && !b.merged_into) || b.id === originalBudget),
  ),
)
// 幣別改變或預算清單載入完成時，已指定但不在可選清單內的預算才清除
watch(
  () => [currency.value, budgetsLoaded.value] as const,
  () => {
    if (!budgetsLoaded.value) return
    if (budgetModel.value && !budgetOptions.value.some((b) => b.id === budgetModel.value)) set({ budget_override_id: null })
  },
)
</script>

<template>
  <div class="form">
    <label class="field">
      <span class="lbl">金額</span>
      <input v-model="amount" type="text" inputmode="decimal" name="amount" :disabled="lk('amount')" :aria-invalid="!!err('amount')" />
      <span v-if="err('amount')" class="err" role="alert">{{ err('amount') }}</span>
    </label>
    <label class="field">
      <span class="lbl">幣別</span>
      <select v-model="currencyModel" name="currency" :disabled="lk('currency')" :aria-invalid="!!err('currency')">
        <option value="TWD">TWD</option>
        <option value="USD">USD</option>
      </select>
      <span v-if="err('currency')" class="err" role="alert">{{ err('currency') }}</span>
    </label>
    <label class="field">
      <span class="lbl">店家</span>
      <input v-model="merchant" type="text" name="merchant" :disabled="lk('merchant')" :aria-invalid="!!err('merchant')" />
      <span v-if="err('merchant')" class="err" role="alert">{{ err('merchant') }}</span>
    </label>
    <label class="field">
      <span class="lbl">品項</span>
      <input v-model="item" type="text" name="item" :disabled="lk('item')" :aria-invalid="!!err('item')" />
      <span v-if="err('item')" class="err" role="alert">{{ err('item') }}</span>
    </label>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
    <label class="field">
      <span class="lbl">分類</span>
      <select v-model="categoryId" name="category_id" :disabled="lk('category_id')" :aria-invalid="!!err('category_id')">
        <option v-for="c in options" :key="c.id" :value="c.id">{{ categoryLabel(categories, c.id) }}</option>
      </select>
      <span v-if="err('category_id')" class="err" role="alert">{{ err('category_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">預算</span>
      <select v-model="budgetModel" name="budget_override_id" :disabled="lk('budget_override_id')" :aria-invalid="!!err('budget_override_id')">
        <option value="">依分類規則</option>
        <option v-for="b in budgetOptions" :key="b.id" :value="b.id">{{ categoryLabel(budgets, b.id) }}</option>
      </select>
      <span v-if="err('budget_override_id')" class="err" role="alert">{{ err('budget_override_id') }}</span>
    </label>
    <fieldset v-if="tagOptions.length" class="field tags">
      <legend class="lbl">標籤</legend>
      <label v-for="t in tagOptions" :key="t.id" class="tag">
        <input v-model="tagModel" type="checkbox" :value="t.id" :disabled="lk('tag_ids')" />
        <span>{{ t.name }}</span>
      </label>
      <span v-if="err('tag_ids')" class="err" role="alert">{{ err('tag_ids') }}</span>
    </fieldset>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
