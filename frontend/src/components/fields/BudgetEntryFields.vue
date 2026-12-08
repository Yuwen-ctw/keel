<script setup lang="ts">
import { computed } from 'vue'
import { useCatalog, type Category } from '../../lib/catalog'
import { isLocked, type BudgetEntryLine } from '../../lib/financeLines'
import { useFieldModel } from './useFieldModel'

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
}>()
const emit = defineEmits<{ 'update:modelValue': [BudgetEntryLine] }>()

// 目錄來源只在 setup 決定一次：這幾個目錄 props 不可在 undefined 與有值之間切換
const catalog = props.budgets ? null : useCatalog()
const budgets = computed(() => props.budgets ?? catalog?.budget.data.value ?? [])

const { bind } = useFieldModel(props, (x) => emit('update:modelValue', x))
const budgetId = bind('budget_id')
const kind = bind('kind', (k) => k as string)
const amount = bind('amount')
const note = bind('note')

const lk = (name: string) => isLocked(props.locked, name) || !!props.disabled
const err = (name: string) => props.errors?.[name]

const budgetOptions = computed(() => budgets.value.filter((b) => b.status !== 'archived' || b.id === budgetId.value))
const currency = computed(() => budgets.value.find((b) => b.id === budgetId.value)?.currency ?? null)
</script>

<template>
  <div class="form">
    <label class="field">
      <span class="lbl">預算</span>
      <select v-model="budgetId" name="budget_id" :disabled="lk('budget_id')" :aria-invalid="!!err('budget_id')">
        <option v-for="b in budgetOptions" :key="b.id" :value="b.id">{{ b.name }}</option>
      </select>
      <span v-if="err('budget_id')" class="err" role="alert">{{ err('budget_id') }}</span>
    </label>
    <label v-if="!hideKind" class="field">
      <span class="lbl">類型</span>
      <select v-model="kind" name="kind" :disabled="lk('kind')" :aria-invalid="!!err('kind')">
        <option value="allocation">撥入</option>
        <option value="withdrawal">提領</option>
        <option value="move">移轉</option>
      </select>
      <span v-if="err('kind')" class="err" role="alert">{{ err('kind') }}</span>
    </label>
    <label class="field">
      <span class="lbl">金額{{ currency ? `（${currency}）` : '' }}</span>
      <input v-model="amount" type="text" inputmode="decimal" name="amount" :disabled="lk('amount')" :aria-invalid="!!err('amount')" />
      <span v-if="err('amount')" class="err" role="alert">{{ err('amount') }}</span>
    </label>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
