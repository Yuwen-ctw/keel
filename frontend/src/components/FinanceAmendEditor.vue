<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ApiError } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import { AMEND_LOCKED, amendFormLine, amendSet, type AmendTarget, type Amendment } from '../lib/amendmentEdit'
import { routeItemError } from '../lib/itemErrors'
import ExpenseForm from './ExpenseForm.vue'
import IncomeForm from './IncomeForm.vue'
import BudgetEntryForm from './BudgetEntryForm.vue'
import TransferForm from './TransferForm.vue'
import TradeForm from './TradeForm.vue'
import BalanceForm from './BalanceForm.vue'
import Button from './Button.vue'
import RemoveItemConfirm from './RemoveItemConfirm.vue'

const props = defineProps<{
  amendment: Amendment
  count: number
  index: number
  busy: boolean
  error: ApiError | null
  // error 來自移除這一項的請求
  removed: boolean
  describe: (j: number) => string | null
  // 作廢項目要顯示的內容；沒給時以目前內容組成
  summary?: string
}>()
const emit = defineEmits<{ save: [set: Record<string, unknown>]; remove: []; cancel: [] }>()

const catalog = useCatalog()
const expenseCats = computed(() => catalog.expense.data.value ?? [])
const incomeCats = computed(() => catalog.income.data.value ?? [])
const budgetCats = computed(() => catalog.budget.data.value ?? [])
const tagCats = computed(() => catalog.tag.data.value ?? [])
const accounts = computed(() => catalog.accounts.data.value ?? [])

const target = computed(() => props.amendment.target as AmendTarget)
const current = computed(() => props.amendment.current ?? {})
const isVoid = computed(() => props.amendment.action === 'void')
const locked = computed(() => AMEND_LOCKED[target.value] ?? [])
// 初始值為目前內容套上提案的修改
const line = computed(() => amendFormLine(target.value, current.value, props.amendment.set ?? {}))
const asLine = <T,>(): T => line.value as unknown as T

// 預算異動只能改成與目前預算同幣別的預算
const entryBudgets = computed(() => {
  const cur = budgetCats.value.find((b) => b.id === current.value.budget_id)?.currency ?? 'TWD'
  return budgetCats.value.filter((b) => (b.currency ?? 'TWD') === cur)
})

const localError = ref('')
// 確認移除時以確認列取代表單；表單只是隱藏，取消後保留已輸入的內容
const confirming = ref(false)

const routed = computed(() =>
  props.error ? routeItemError(props.error, 'amendments', props.index, props.removed, props.describe) : null,
)
// 欄位錯誤的欄位名為 set.<欄位>：交給表單；其他錯誤顯示在面板上方
const fieldKey = computed(() => {
  const f = routed.value?.field
  return f?.startsWith('set.') ? f.slice(4) : ''
})
const formErrors = computed<Record<string, string>>(() =>
  fieldKey.value && routed.value ? { [fieldKey.value]: routed.value.message } : {},
)
const topError = computed(() => localError.value || (routed.value && !fieldKey.value ? routed.value.message : ''))

const voidText = computed(() => {
  if (props.summary !== undefined) return props.summary
  const c = current.value
  return [c.merchant, c.item, c.amount].filter(Boolean).map(String).join(' ')
})

function submit(submitted: unknown) {
  localError.value = ''
  const set = amendSet(target.value, submitted as Record<string, unknown>, current.value)
  if (Object.keys(set).length === 0) {
    localError.value = '與目前內容相同'
    return
  }
  emit('save', set)
}
</script>

<template>
  <div class="editor">
    <p v-if="topError" class="err" role="alert">{{ topError }}</p>
    <RemoveItemConfirm v-if="confirming" v-model:confirming="confirming" :busy="busy" @remove="emit('remove')" />
    <template v-if="isVoid">
      <template v-if="!confirming">
        <del class="strike">{{ voidText }}</del>
        <div class="actions">
          <Button variant="secondary" :disabled="busy" @click="emit('cancel')">取消</Button>
          <RemoveItemConfirm v-if="count > 1" v-model:confirming="confirming" :busy="busy" />
        </div>
      </template>
    </template>
    <div v-else v-show="!confirming">
      <ExpenseForm
        v-if="target === 'expense_line'"
        :expense="asLine()"
        :categories="expenseCats"
        :tags="tagCats"
        :budgets="budgetCats"
        :budgets-loaded="catalog.budget.data.value !== null"
        :saving="busy"
        :locked="locked"
        :errors="formErrors"
        @submit="submit"
        @cancel="emit('cancel')"
      >
        <template #extra><RemoveItemConfirm v-if="count > 1" v-model:confirming="confirming" :busy="busy" /></template>
      </ExpenseForm>
      <IncomeForm
        v-else-if="target === 'income_line'"
        :line="asLine()"
        :categories="incomeCats"
        :accounts="accounts"
        :saving="busy"
        :locked="locked"
        :errors="formErrors"
        @submit="submit"
        @cancel="emit('cancel')"
      >
        <template #extra><RemoveItemConfirm v-if="count > 1" v-model:confirming="confirming" :busy="busy" /></template>
      </IncomeForm>
      <BudgetEntryForm
        v-else-if="target === 'budget_entry'"
        :line="asLine()"
        :budgets="entryBudgets"
        :saving="busy"
        :locked="locked"
        :errors="formErrors"
        @submit="submit"
        @cancel="emit('cancel')"
      >
        <template #extra><RemoveItemConfirm v-if="count > 1" v-model:confirming="confirming" :busy="busy" /></template>
      </BudgetEntryForm>
      <TransferForm
        v-else-if="target === 'transfer'"
        :line="asLine()"
        :accounts="accounts"
        :saving="busy"
        :locked="locked"
        :errors="formErrors"
        @submit="submit"
        @cancel="emit('cancel')"
      >
        <template #extra><RemoveItemConfirm v-if="count > 1" v-model:confirming="confirming" :busy="busy" /></template>
      </TransferForm>
      <TradeForm
        v-else-if="target === 'investment_trade'"
        :line="asLine()"
        :accounts="accounts"
        :saving="busy"
        :locked="locked"
        :errors="formErrors"
        @submit="submit"
        @cancel="emit('cancel')"
      >
        <template #extra><RemoveItemConfirm v-if="count > 1" v-model:confirming="confirming" :busy="busy" /></template>
      </TradeForm>
      <BalanceForm
        v-else-if="target === 'balance_snapshot'"
        :line="asLine()"
        :accounts="accounts"
        :saving="busy"
        :locked="locked"
        :errors="formErrors"
        @submit="submit"
        @cancel="emit('cancel')"
      >
        <template #extra><RemoveItemConfirm v-if="count > 1" v-model:confirming="confirming" :busy="busy" /></template>
      </BalanceForm>
    </div>
  </div>
</template>

<style scoped src="./lineForm.css"></style>
<style scoped>
.editor {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.err {
  color: var(--danger);
  font-size: var(--fs-md);
  margin: 0;
}
.strike {
  color: var(--text-muted);
}
.actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}
</style>
