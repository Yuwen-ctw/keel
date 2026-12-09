<script setup lang="ts">
import { computed } from 'vue'
import { catalogList, useCatalog, type Category } from '../../lib/catalog'
import { isLocked, type BudgetEntryLine } from '../../lib/financeLines'
import { catalogCtx } from '../../lib/items/ctx'
import { budgetEntryDef } from '../../lib/items/finance'
import ItemField from '../ItemField.vue'
import { useFieldModel, useOriginal } from './useFieldModel'

// 受控欄位區：目錄預設取自 useCatalog；外框表單可傳入同名 props 覆寫
const props = defineProps<{
  modelValue: BudgetEntryLine
  errors?: Record<string, string>
  locked?: string[]
  disabled?: boolean
  original?: Partial<BudgetEntryLine>
  budgets?: Category[]
  // 類型已由上層決定時不顯示類型欄
  hideKind?: boolean
  // 只列這個幣別的預算（修改提案只能改成同幣別的預算）；目前選的預算一律保留
  onlyCurrency?: string
}>()
const emit = defineEmits<{ 'update:modelValue': [BudgetEntryLine] }>()

// 目錄來源只在 setup 決定一次：這幾個目錄 props 不可在 undefined 與有值之間切換
const catalog = props.budgets ? null : useCatalog()
const budgets = computed(() => props.budgets ?? catalog?.budget.data.value ?? [])

const { set, bind } = useFieldModel(props, (x) => emit('update:modelValue', x))
const budgetId = bind('budget_id')
const kind = bind('kind', (k) => k as string)
const amount = bind('amount')
const note = bind('note')

const lk = (name: string) => isLocked(props.locked, name) || !!props.disabled
const err = (name: string) => props.errors?.[name]

// 原值比對：名稱依目錄狀態顯示（外框傳入的清單視為已載入）
const ctx = computed(() => catalogCtx({ budgetCats: props.budgets ?? (catalog ? catalogList(catalog.budget) : null) }))
const { mark, restore } = useOriginal({
  value: () => props.modelValue,
  original: () => props.original,
  set,
  def: () => budgetEntryDef,
  ctx: () => ctx.value,
})

const budgetOptions = computed(() =>
  budgets.value.filter(
    (b) =>
      b.id === budgetId.value ||
      (b.status !== 'archived' && (!props.onlyCurrency || (b.currency ?? 'TWD') === props.onlyCurrency)),
  ),
)
const currency = computed(() => budgets.value.find((b) => b.id === budgetId.value)?.currency ?? null)
// 顯示在欄位下的錯誤鍵（依目前顯示的欄位）：其餘錯誤由彈窗顯示在表單上方
defineExpose({ errorKeys: computed(() => ['budget_id', 'amount', 'note', ...(props.hideKind ? [] : ['kind'])]) })
</script>

<template>
  <div class="form">
    <ItemField class="field" label="預算" :error="err('budget_id')" :original="mark('budget_id')" :disabled="lk('budget_id')" @restore="restore('budget_id')">
      <select v-model="budgetId" name="budget_id" :disabled="lk('budget_id')" :aria-invalid="!!err('budget_id')">
        <option v-for="b in budgetOptions" :key="b.id" :value="b.id">{{ b.name }}</option>
      </select>
    </ItemField>
    <ItemField v-if="!hideKind" class="field" label="類型" :error="err('kind')" :original="mark('kind')" :disabled="lk('kind')" @restore="restore('kind')">
      <select v-model="kind" name="kind" :disabled="lk('kind')" :aria-invalid="!!err('kind')">
        <option value="allocation">撥入</option>
        <option value="withdrawal">提領</option>
        <option value="move">移轉</option>
      </select>
    </ItemField>
    <ItemField
      class="field"
      :label="`金額${currency ? `（${currency}）` : ''}`"
      :error="err('amount')"
      :original="mark('amount')"
      :disabled="lk('amount')"
      @restore="restore('amount')"
    >
      <input v-model="amount" type="text" inputmode="decimal" name="amount" :disabled="lk('amount')" :aria-invalid="!!err('amount')" />
    </ItemField>
    <ItemField class="field" label="備註" :error="err('note')" :original="mark('note')" :disabled="lk('note')" @restore="restore('note')">
      <input v-model="note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
    </ItemField>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
