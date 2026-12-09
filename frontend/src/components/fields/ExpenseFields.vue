<script setup lang="ts">
import { computed, watch } from 'vue'
import { catalogList, categoryLabel, useCatalog, type Category } from '../../lib/catalog'
import { isLocked } from '../../lib/financeLines'
import { catalogCtx } from '../../lib/items/ctx'
import { expenseDef } from '../../lib/items/finance'
import type { Currency } from '../../lib/money'
import type { ExpenseLine } from '../ExpenseForm.vue'
import ItemField from '../ItemField.vue'
import { useFieldModel, useOriginal } from './useFieldModel'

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

// 原值比對：名稱依目錄狀態顯示（外框傳入的清單視為已載入）
const ctx = computed(() =>
  catalogCtx({
    expenseCats: props.categories ?? (catalog ? catalogList(catalog.expense) : null),
    tagCats: props.tags ?? (catalog ? catalogList(catalog.tag) : null),
    budgetCats: props.budgets ?? (catalog ? catalogList(catalog.budget) : null),
  }),
)
const { mark, restore, patchOf } = useOriginal({
  value: () => props.modelValue,
  original: () => props.original,
  set,
  def: () => expenseDef,
  ctx: () => ctx.value,
})

const options = computed(() => categories.value.filter((c) => c.status !== 'archived' || c.id === categoryId.value))
const tagOptions = computed(() => tags.value.filter((t) => t.status !== 'archived' || tagModel.value.includes(t.id)))
// 預算只列與支出同幣別、啟用中的預算；原值與目前指定的預算即使已封存也保留
const budgetOptions = computed(() =>
  budgets.value.filter(
    (b) =>
      (b.currency ?? 'TWD') === currency.value &&
      ((b.status === 'active' && !b.merged_into) ||
        b.id === props.original?.budget_override_id ||
        b.id === budgetModel.value),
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
// 顯示在欄位下的錯誤鍵（依目前顯示的欄位）：其餘錯誤由彈窗顯示在表單上方
defineExpose({
  errorKeys: computed(() => ['amount', 'currency', 'merchant', 'item', 'note', 'category_id', 'budget_override_id', ...(tagOptions.value.length ? ['tag_ids'] : [])]),
})
</script>

<template>
  <div class="form">
    <ItemField class="field" label="金額" :error="err('amount')" :original="mark('amount')" :disabled="lk('amount')" @restore="restore('amount')">
      <input v-model="amount" type="text" inputmode="decimal" name="amount" :disabled="lk('amount')" :aria-invalid="!!err('amount')" />
    </ItemField>
    <!-- 幣別沒有自己的欄位文字：以金額的文字比對（原本的金額依原幣別顯示） -->
    <ItemField
      class="field"
      label="幣別"
      :error="err('currency')"
      :original="mark('amount', patchOf('currency'))"
      :disabled="lk('currency')"
      @restore="restore('amount', patchOf('currency'))"
    >
      <select v-model="currencyModel" name="currency" :disabled="lk('currency')" :aria-invalid="!!err('currency')">
        <option value="TWD">TWD</option>
        <option value="USD">USD</option>
      </select>
    </ItemField>
    <ItemField class="field" label="店家" :error="err('merchant')" :original="mark('merchant')" :disabled="lk('merchant')" @restore="restore('merchant')">
      <input v-model="merchant" type="text" name="merchant" :disabled="lk('merchant')" :aria-invalid="!!err('merchant')" />
    </ItemField>
    <ItemField class="field" label="品項" :error="err('item')" :original="mark('item')" :disabled="lk('item')" @restore="restore('item')">
      <input v-model="item" type="text" name="item" :disabled="lk('item')" :aria-invalid="!!err('item')" />
    </ItemField>
    <ItemField class="field" label="備註" :error="err('note')" :original="mark('note')" :disabled="lk('note')" @restore="restore('note')">
      <input v-model="note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
    </ItemField>
    <ItemField class="field" label="分類" :error="err('category_id')" :original="mark('category_id')" :disabled="lk('category_id')" @restore="restore('category_id')">
      <select v-model="categoryId" name="category_id" :disabled="lk('category_id')" :aria-invalid="!!err('category_id')">
        <option v-for="c in options" :key="c.id" :value="c.id">{{ categoryLabel(categories, c.id) }}</option>
      </select>
    </ItemField>
    <ItemField
      class="field"
      label="預算"
      :error="err('budget_override_id')"
      :original="mark('budget_override_id')"
      :disabled="lk('budget_override_id')"
      @restore="restore('budget_override_id')"
    >
      <select v-model="budgetModel" name="budget_override_id" :disabled="lk('budget_override_id')" :aria-invalid="!!err('budget_override_id')">
        <option value="">依分類規則</option>
        <option v-for="b in budgetOptions" :key="b.id" :value="b.id">{{ categoryLabel(budgets, b.id) }}</option>
      </select>
    </ItemField>
    <ItemField
      v-if="tagOptions.length"
      class="field"
      group
      label="標籤"
      :error="err('tag_ids')"
      :original="mark('tag_ids')"
      :disabled="lk('tag_ids')"
      @restore="restore('tag_ids')"
    >
      <div class="tags">
        <label v-for="t in tagOptions" :key="t.id" class="tag">
          <input v-model="tagModel" type="checkbox" :value="t.id" :disabled="lk('tag_ids')" />
          <span>{{ t.name }}</span>
        </label>
      </div>
    </ItemField>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
