<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ApiError } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import { useFinanceDisplay } from '../lib/financeDisplay'
import { editableLines, type Finance, type LineKind } from '../lib/financeLines'
import { negateMoney } from '../lib/money'
import DeductAccountField from './DeductAccountField.vue'
import ExpenseForm, { type ExpenseLine } from './ExpenseForm.vue'
import IncomeForm from './IncomeForm.vue'
import BudgetEntryForm from './BudgetEntryForm.vue'
import TransferForm from './TransferForm.vue'
import TradeForm from './TradeForm.vue'
import BalanceForm from './BalanceForm.vue'

const props = defineProps<{
  finance: Finance
  occurredOn: string | null
  saving: boolean
  error: ApiError | null
  // 週期性範本：唯一一筆支出可設定扣款帳戶
  deduction?: boolean
  // 開啟時選取的明細（依 editableLines 的順序，與卡片項目順序相同）
  start?: number
}>()
const emit = defineEmits<{
  submit: [value: { finance: Finance; occurred_on: string | null }]
  cancel: []
}>()

const catalog = useCatalog()
const expenseCats = computed(() => catalog.expense.data.value ?? [])
const incomeCats = computed(() => catalog.income.data.value ?? [])
const budgetCats = computed(() => catalog.budget.data.value ?? [])
const tagCats = computed(() => catalog.tag.data.value ?? [])
const accounts = computed(() => catalog.accounts.data.value ?? [])
const { lineLabel } = useFinanceDisplay()

const refs = computed(() => editableLines(props.finance))
const pick = ref(props.start ?? 0)
const current = computed(() => refs.value[pick.value] ?? refs.value[0])

// 只有恰好一筆支出且至多一筆餘額列時才能設定扣款帳戶；初值為唯一一筆扣款快照的帳戶。
// 有兩筆以上餘額列時隱藏此欄並保留原餘額列，各列仍可個別編輯
const showDeduct = computed(
  () => !!props.deduction && props.finance.expenses?.length === 1 && (props.finance.balances?.length ?? 0) <= 1,
)
// 編輯器每次開啟才掛載（RecurringSettings 以 mode 切換），finance 不會在掛載期間改變，初值只讀一次
const deductAccount = ref<string | null>(props.finance.balances?.find((b) => b.delta != null)?.account_id ?? null)
const deductOnCurrent = computed(() => showDeduct.value && current.value?.kind === 'expenses')

const date = ref(props.occurredOn ?? '')
const dateLocalError = ref('')

const LINE_ERROR = /(expenses|incomes|budget_entries|transfers|balances|trades)\[(\d+)\]\.(\w+)$/
// 後端錯誤：屬於目前這筆的欄位交給表單，日期顯示在日期欄，其他顯示在表單上方
const formErrors = computed<Record<string, string>>(() => {
  const e = props.error
  const m = e ? LINE_ERROR.exec(e.field ?? '') : null
  if (!e || !m || !current.value) return {}
  if (deductOnCurrent.value && m[1] === 'balances' && m[2] === '0') return { deduct_account: e.message }
  return m[1] === current.value.kind && Number(m[2]) === current.value.index ? { [m[3]]: e.message } : {}
})
const dateError = computed(() => dateLocalError.value || (props.error?.field === 'occurred_on' ? props.error.message : ''))
const generalError = computed(() => {
  const e = props.error
  if (!e || e.field === 'occurred_on') return ''
  const m = LINE_ERROR.exec(e.field ?? '')
  if (m && deductOnCurrent.value && m[1] === 'balances' && m[2] === '0') return ''
  if (m && current.value && m[1] === current.value.kind && Number(m[2]) === current.value.index) return ''
  return e.message
})

function lineAt<T>(kind: LineKind, index: number): T {
  return (props.finance[kind] as unknown[])[index] as T
}

function submit(line: unknown) {
  const cur = current.value
  if (!cur) return
  dateLocalError.value = ''
  if (props.occurredOn !== null && date.value.trim() === '') {
    dateLocalError.value = '請選擇日期'
    return
  }
  if (deductOnCurrent.value) {
    const id = deductAccount.value
    const balances = id ? [{ account_id: id, delta: negateMoney((line as ExpenseLine).amount) }] : []
    emit('submit', {
      finance: { ...props.finance, expenses: [line as ExpenseLine], balances } as Finance,
      occurred_on: props.occurredOn === null ? null : date.value,
    })
    return
  }
  const list = (props.finance[cur.kind] as unknown[]).map((x, i) => (i === cur.index ? line : x))
  emit('submit', {
    finance: { ...props.finance, [cur.kind]: list } as Finance,
    occurred_on: props.occurredOn === null ? null : date.value,
  })
}
</script>

<template>
  <div v-if="current" class="editor">
    <label v-if="occurredOn !== null" class="field">
      <span class="lbl">日期</span>
      <input v-model="date" type="date" name="occurred_on" :aria-invalid="!!dateError" />
      <span v-if="dateError" class="err" role="alert">{{ dateError }}</span>
    </label>
    <label v-if="refs.length > 1" class="field">
      <span class="lbl">要修改的明細</span>
      <select v-model.number="pick" aria-label="要修改的明細">
        <option v-for="(r, i) in refs" :key="`${r.kind}:${r.index}`" :value="i">{{ lineLabel(finance, r) }}</option>
      </select>
    </label>
    <p v-if="generalError" class="err" role="alert">{{ generalError }}</p>
    <ExpenseForm
      v-if="current.kind === 'expenses'"
      :key="`${current.kind}:${current.index}`"
      :expense="lineAt(current.kind, current.index)"
      :categories="expenseCats"
      :tags="tagCats"
      :budgets="budgetCats"
      :budgets-loaded="catalog.budget.data.value !== null"
      :saving="saving"
      :errors="formErrors"
      @submit="submit"
      @cancel="emit('cancel')"
    >
      <template v-if="showDeduct" #fields="{ amount, currency }">
        <DeductAccountField
          v-model="deductAccount"
          :accounts="accounts"
          :currency="currency"
          :amount="amount"
          :balances="null"
          :disabled="saving"
          :error="formErrors.deduct_account"
        />
      </template>
    </ExpenseForm>
    <IncomeForm
      v-else-if="current.kind === 'incomes'"
      :key="`${current.kind}:${current.index}`"
      :line="lineAt(current.kind, current.index)"
      :categories="incomeCats"
      :accounts="accounts"
      :saving="saving"
      :errors="formErrors"
      @submit="submit"
      @cancel="emit('cancel')"
    />
    <BudgetEntryForm
      v-else-if="current.kind === 'budget_entries'"
      :key="`${current.kind}:${current.index}`"
      :line="lineAt(current.kind, current.index)"
      :budgets="budgetCats"
      :saving="saving"
      :errors="formErrors"
      @submit="submit"
      @cancel="emit('cancel')"
    />
    <TransferForm
      v-else-if="current.kind === 'transfers'"
      :key="`${current.kind}:${current.index}`"
      :line="lineAt(current.kind, current.index)"
      :accounts="accounts"
      :saving="saving"
      :errors="formErrors"
      @submit="submit"
      @cancel="emit('cancel')"
    />
    <BalanceForm
      v-else-if="current.kind === 'balances'"
      :key="`${current.kind}:${current.index}`"
      :line="lineAt(current.kind, current.index)"
      :accounts="accounts"
      :saving="saving"
      :errors="formErrors"
      @submit="submit"
      @cancel="emit('cancel')"
    />
    <TradeForm
      v-else-if="current.kind === 'trades'"
      :key="`${current.kind}:${current.index}`"
      :line="lineAt(current.kind, current.index)"
      :accounts="accounts"
      :saving="saving"
      :errors="formErrors"
      @submit="submit"
      @cancel="emit('cancel')"
    />
  </div>
</template>

<style scoped src="./lineForm.css"></style>
<style scoped>
.editor {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
</style>
