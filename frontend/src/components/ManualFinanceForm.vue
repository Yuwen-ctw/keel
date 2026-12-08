<script lang="ts">
export type FinanceKind = 'expense' | 'income' | 'trade' | 'budget' | 'transfer'
export type BudgetKind = 'allocation' | 'withdrawal' | 'move'

// 送出結果不明時保留的表單內容，重開時還原；line 為該種類送出的那一行（移轉為兩行）
export interface FinanceSnapshot {
  kind: FinanceKind
  budgetKind: BudgetKind
  date: string
  line: unknown
  deductAccountId?: string | null
}
</script>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api, type ApiError } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import { todayTaipei } from '../lib/dates'
import type { BudgetEntryLine, IncomeLine, ManualFinancePayload, TradeLine, TransferLine } from '../lib/financeLines'
import { isFormError, STALE_MESSAGE, type useManualCreate } from '../lib/manualCreate'
import { negateMoney } from '../lib/money'
import { showError, showNotice } from '../lib/notice'
import { useResource } from '../lib/useResource'
import BudgetEntryForm from './BudgetEntryForm.vue'
import BudgetMoveForm from './BudgetMoveForm.vue'
import Button from './Button.vue'
import DeductAccountField from './DeductAccountField.vue'
import ExpenseForm, { type ExpenseLine } from './ExpenseForm.vue'
import IncomeForm from './IncomeForm.vue'
import TradeForm from './TradeForm.vue'
import TransferForm from './TransferForm.vue'

const props = defineProps<{
  initialKind: 'expense' | 'income'
  manual: ReturnType<typeof useManualCreate<FinanceSnapshot>>
}>()
const emit = defineEmits<{
  saved: [kind: FinanceKind]
  cancel: []
}>()

const KINDS: { value: FinanceKind; label: string }[] = [
  { value: 'expense', label: '支出' },
  { value: 'income', label: '收入' },
  { value: 'trade', label: '投資' },
  { value: 'budget', label: '預算' },
  { value: 'transfer', label: '轉移' },
]
const FINANCE_KEY = { expense: 'expenses', income: 'incomes', trade: 'trades', budget: 'budget_entries', transfer: 'transfers' } as const
const LINE_ERROR = /^(expenses|incomes|budget_entries|trades|transfers|balances)\[(\d+)\]\.(\w+)$/
// 表單上有欄位可顯示的錯誤鍵，其餘顯示在表單上方
const FIELD_KEYS: Record<string, string[]> = {
  expense: ['amount', 'currency', 'merchant', 'item', 'note', 'category_id', 'budget_override_id', 'tag_ids'],
  income: ['amount', 'currency', 'category_id', 'account_id', 'note'],
  trade: ['account_id', 'symbol', 'name', 'asset_class', 'quantity', 'price', 'fee', 'tax', 'note'],
  budget: ['budget_id', 'amount', 'note'],
  transfer: ['from_account_id', 'to_account_id', 'amount_from', 'note'],
}

const catalog = useCatalog()
const resources = [catalog.expense, catalog.income, catalog.tag, catalog.budget, catalog.accounts]
const ready = computed(() => resources.every((r) => r.data.value !== null))
const loadError = computed(() => resources.find((r) => r.error.value)?.error.value ?? null)
function retry() {
  for (const r of resources) if (r.error.value) void r.reload()
}

// 標的清單只在投資種類第一次用到時才載入
const instruments = shallowRef<ReturnType<typeof useResource<{ symbol: string; market: string }[]>> | null>(null)
function ensureInstruments() {
  if (!instruments.value)
    instruments.value = useResource(
      async () => (await api<{ items: { symbol: string; market: string }[] }>('GET', '/v1/instruments')).items,
    )
}
// 各帳戶最新餘額只在支出種類第一次用到時才載入
type BalanceRow = { account_id: string; amount: string; as_of?: string }
const balanceRes = shallowRef<ReturnType<typeof useResource<BalanceRow[]>> | null>(null)
function ensureBalances() {
  if (!balanceRes.value)
    balanceRes.value = useResource(
      async () => (await api<{ accounts: BalanceRow[] }>('GET', '/v1/reports/accounts')).accounts,
    )
}
const balanceData = computed(() => balanceRes.value?.data.value ?? null)

const instData = computed(() => instruments.value?.data.value ?? null)
const instError = computed(() => instruments.value?.error.value ?? null)

const expenseCats = computed(() => catalog.expense.data.value ?? [])
const incomeCats = computed(() => catalog.income.data.value ?? [])
const tagCats = computed(() => catalog.tag.data.value ?? [])
const budgetCats = computed(() => catalog.budget.data.value ?? [])
const accounts = computed(() => catalog.accounts.data.value ?? [])
const brokerages = computed(() => accounts.value.filter((a) => a.type === 'brokerage' && a.status !== 'closed'))
// 轉移只在啟用中的現金帳戶之間；transferPair 為第一個有兩個以上帳戶的幣別的前兩個帳戶
const transferAccounts = computed(() => accounts.value.filter((a) => a.type === 'cash' && a.status === 'active'))
const transferPair = computed(() => {
  for (const a of transferAccounts.value) {
    const b = transferAccounts.value.find((x) => x.currency === a.currency && x.id !== a.id)
    if (b) return [a.id, b.id] as const
  }
  return null
})
const usableBudgets = computed(() => budgetCats.value.filter((b) => b.status === 'active' && !b.merged_into))

const snap = props.manual.restore.value
const kind = ref<FinanceKind>(snap?.kind ?? props.initialKind)
const budgetKind = ref<BudgetKind>(snap?.budgetKind ?? 'allocation')
const date = ref(snap?.date ?? todayTaipei())
const busy = computed(() => props.manual.busy.value)
const deductAccount = ref<string | null>(snap?.deductAccountId ?? null)
if (kind.value === 'trade') ensureInstruments()
if (kind.value === 'expense') ensureBalances()

// 目前這個種類表單的初始內容；換種類時重新產生，表單以 seedKey 重建
const seed = shallowRef<unknown>(null)
const seedKey = ref(0)
let pendingRestore = snap

function blankLine(): unknown {
  switch (kind.value) {
    case 'expense':
      return {
        amount: '',
        currency: 'TWD',
        category_id: expenseCats.value.find((c) => c.status !== 'archived')?.id ?? '',
        merchant: '',
        item: '',
        note: '',
        tag_ids: [],
        budget_override_id: null,
      } satisfies ExpenseLine
    case 'income':
      return {
        amount: '',
        currency: 'TWD',
        category_id: incomeCats.value.find((c) => c.status !== 'archived')?.id ?? '',
        account_id: null,
        note: '',
      } satisfies IncomeLine
    case 'trade':
      return {
        account_id: brokerages.value[0]?.id ?? '',
        symbol: '',
        quantity: '',
        price: '',
        fee: '0',
        tax: '0',
        note: '',
      } satisfies TradeLine
    case 'transfer':
      return {
        from_account_id: transferPair.value?.[0] ?? '',
        to_account_id: transferPair.value?.[1] ?? '',
        amount_from: '',
        amount_to: '',
        fx_rate: null,
        note: '',
      } satisfies TransferLine
    default:
      if (budgetKind.value === 'move') return undefined
      return {
        budget_id: usableBudgets.value[0]?.id ?? '',
        kind: budgetKind.value,
        amount: '',
        note: '',
      } satisfies BudgetEntryLine
  }
}

// 須在帶 immediate 的 watch 之前宣告：目錄已載入時 reseed 會在 setup 中同步執行
const lineErrors = ref<Record<string, string>>({})
const generalError = ref('')
const dateError = ref('')
function clearErrors() {
  lineErrors.value = {}
  generalError.value = ''
  dateError.value = ''
}

function reseed() {
  seed.value = blankLine()
  seedKey.value++
  clearErrors()
}
watch(
  ready,
  (v) => {
    if (!v || seedKey.value > 0) return
    if (pendingRestore) {
      seed.value = pendingRestore.line
      seedKey.value++
      pendingRestore = null
    } else reseed()
  },
  { immediate: true },
)

function pickKind(k: FinanceKind) {
  if (busy.value || k === kind.value) return
  kind.value = k
  if (k === 'trade') ensureInstruments()
  if (k === 'expense') ensureBalances()
  deductAccount.value = null
  reseed()
}
function pickBudgetKind(e: Event) {
  if (busy.value) return
  budgetKind.value = (e.target as HTMLSelectElement).value as BudgetKind
  reseed()
}

const isMove = computed(() => kind.value === 'budget' && budgetKind.value === 'move')

function mapError(e: ApiError) {
  if (e.field === 'occurred_on') {
    dateError.value = e.message
    return
  }
  const m = LINE_ERROR.exec(e.field ?? '')
  if (m && m[1] === 'balances' && kind.value === 'expense' && m[2] === '0') {
    lineErrors.value = { deduct_account: e.message }
    return
  }
  // 轉移的扣款依送出順序：balances[0] 為轉出帳戶、balances[1] 為轉入帳戶
  if (m && m[1] === 'balances' && kind.value === 'transfer' && (m[2] === '0' || m[2] === '1')) {
    lineErrors.value = { [m[2] === '0' ? 'from_account_id' : 'to_account_id']: e.message }
    return
  }
  if (m && m[1] === FINANCE_KEY[kind.value]) {
    const idx = Number(m[2])
    const f = m[3]
    let key: string | null = null
    if (isMove.value) {
      if (idx > 1) key = null
      else if (f === 'budget_id') key = idx === 0 ? 'from' : 'to'
      else if (f === 'amount') key = idx === 0 ? 'amount_from' : 'amount_to'
      else if (f === 'note') key = 'note'
    } else if (idx === 0 && FIELD_KEYS[kind.value].includes(f)) key = f
    if (key) {
      lineErrors.value = { [key]: e.message }
      return
    }
  }
  generalError.value = e.message
}

let unmounted = false
onBeforeUnmount(() => {
  unmounted = true
})

async function send(finance: ManualFinancePayload, line: unknown, deductAccountId?: string | null) {
  if (busy.value) return
  clearErrors()
  if (date.value.trim() === '') {
    dateError.value = '請選擇日期'
    return
  }
  const savedKind = kind.value
  try {
    const outcome = await props.manual.submit(
      { kind: 'general', occurred_on: date.value, note: '', payload: { finance } },
      { kind: savedKind, budgetKind: budgetKind.value, date: date.value, line, deductAccountId },
    )
    if (outcome === 'stale') showNotice(STALE_MESSAGE)
    emit('saved', savedKind)
  } catch (e) {
    // 儲存中關閉面板後表單已卸載，錯誤無處顯示，改用通知
    if (isFormError(e) && !unmounted) mapError(e)
    else showError(e)
  }
}

const onExpense = (line: ExpenseLine) => {
  const id = deductAccount.value
  const finance: ManualFinancePayload = id
    ? { expenses: [line], balances: [{ account_id: id, delta: negateMoney(line.amount) }] }
    : { expenses: [line] }
  return send(finance, line, id)
}
const onIncome = (line: IncomeLine) => send({ incomes: [line] }, line)
const onTrade = (line: TradeLine) => send({ trades: [line] }, line)
const onBudget = (line: BudgetEntryLine) => send({ budget_entries: [line] }, line)
const onMove = (entries: BudgetEntryLine[]) => send({ budget_entries: entries }, entries)
const onTransfer = (line: TransferLine) =>
  send(
    {
      transfers: [line],
      balances: [
        { account_id: line.from_account_id, delta: negateMoney(line.amount_from) },
        { account_id: line.to_account_id, delta: line.amount_from },
      ],
    },
    line,
  )

// 代號在這個帳戶市場（台幣帳戶 TW、美元帳戶 US）是否已有標的
const emptyText = computed(() => {
  if (kind.value === 'expense' && !expenseCats.value.some((c) => c.status !== 'archived')) return '沒有支出分類'
  if (kind.value === 'income' && !incomeCats.value.some((c) => c.status !== 'archived')) return '沒有收入分類'
  if (kind.value === 'trade' && !brokerages.value.length) return '沒有證券帳戶'
  if (kind.value === 'budget' && !usableBudgets.value.length) return '沒有預算'
  if (kind.value === 'transfer' && !transferPair.value) return '沒有可轉移的帳戶'
  return ''
})

function isKnown(accountId: string, symbol: string): boolean {
  const cur = accounts.value.find((a) => a.id === accountId)?.currency
  const market = cur === 'USD' ? 'US' : 'TW'
  const s = symbol.trim().toUpperCase()
  return (instData.value ?? []).some((i) => i.market === market && i.symbol.toUpperCase() === s)
}
</script>

<template>
  <div v-if="!ready && !loadError" class="empty">
    <p class="status">載入中…</p>
    <div class="actions"><Button variant="secondary" @click="emit('cancel')">取消</Button></div>
  </div>
  <div v-else-if="!ready" class="empty">
    <p class="err" role="alert">{{ loadError?.message }}</p>
    <div class="actions">
      <Button variant="secondary" @click="emit('cancel')">取消</Button>
      <Button variant="secondary" @click="retry">重試</Button>
    </div>
  </div>
  <div v-else class="manual">
    <div class="tabs" aria-label="種類">
      <button
        v-for="k in KINDS"
        :key="k.value"
        type="button"
        class="tab"
        :aria-pressed="kind === k.value"
        :disabled="busy"
        @click="pickKind(k.value)"
      >
        {{ k.label }}
      </button>
    </div>
    <label class="field">
      <span class="lbl">日期</span>
      <input v-model="date" type="date" name="occurred_on" :disabled="busy" :aria-invalid="!!dateError" />
      <span v-if="dateError" class="err" role="alert">{{ dateError }}</span>
    </label>
    <label v-if="kind === 'budget' && usableBudgets.length" class="field">
      <span class="lbl">類型</span>
      <select name="budget_kind" :value="budgetKind" :disabled="busy" @change="pickBudgetKind">
        <option value="allocation">撥入</option>
        <option value="withdrawal">提領</option>
        <option value="move" :disabled="usableBudgets.length < 2">移轉</option>
      </select>
    </label>
    <p v-if="generalError" class="err" role="alert">{{ generalError }}</p>

    <div v-if="emptyText" class="empty">
      <p class="status">{{ emptyText }}</p>
      <div class="actions">
        <Button type="button" variant="secondary" @click="emit('cancel')">取消</Button>
        <Button type="button" disabled>儲存</Button>
      </div>
    </div>
    <template v-else-if="kind === 'expense'">
      <ExpenseForm
        :key="seedKey"
        :expense="seed as ExpenseLine"
        :categories="expenseCats"
        :tags="tagCats"
        :budgets="budgetCats"
        :saving="busy"
        :errors="lineErrors"
        @submit="onExpense"
        @cancel="emit('cancel')"
      >
        <template #fields="{ amount, currency }">
          <DeductAccountField
            v-model="deductAccount"
            :accounts="accounts"
            :currency="currency"
            :amount="amount"
            :balances="balanceData"
            :disabled="busy"
            :error="lineErrors.deduct_account"
          />
        </template>
      </ExpenseForm>
    </template>
    <template v-else-if="kind === 'income'">
      <IncomeForm
        :key="seedKey"
        :line="seed as IncomeLine"
        :categories="incomeCats"
        :accounts="accounts"
        :saving="busy"
        :errors="lineErrors"
        @submit="onIncome"
        @cancel="emit('cancel')"
      />
    </template>
    <template v-else-if="kind === 'trade'">
      <div v-if="instData === null" class="empty">
        <p v-if="!instError" class="status">載入中…</p>
        <p v-else class="err" role="alert">{{ instError.message }}</p>
        <div class="actions">
          <Button variant="secondary" @click="emit('cancel')">取消</Button>
          <Button v-if="instError" variant="secondary" @click="instruments?.reload()">重試</Button>
        </div>
      </div>
      <TradeForm
        v-else
        :key="seedKey"
        :line="seed as TradeLine"
        :accounts="accounts"
        :is-known="isKnown"
        :saving="busy"
        :errors="lineErrors"
        @submit="onTrade"
        @cancel="emit('cancel')"
      />
    </template>
    <TransferForm
      v-else-if="kind === 'transfer'"
      :key="seedKey"
      :line="seed as TransferLine"
      :accounts="transferAccounts"
      same-currency
      :saving="busy"
      :errors="lineErrors"
      @submit="onTransfer"
      @cancel="emit('cancel')"
    />
    <template v-else>
      <BudgetMoveForm
        v-if="budgetKind === 'move'"
        :key="seedKey"
        :budgets="budgetCats"
        :entries="seed as BudgetEntryLine[] | undefined"
        :saving="busy"
        :errors="lineErrors"
        @submit="onMove"
        @cancel="emit('cancel')"
      />
      <BudgetEntryForm
        v-else
        :key="seedKey"
        :line="seed as BudgetEntryLine"
        :budgets="budgetCats"
        hide-kind
        :saving="busy"
        :errors="lineErrors"
        @submit="onBudget"
        @cancel="emit('cancel')"
      />
    </template>
  </div>
</template>

<style scoped src="./lineForm.css"></style>
<style scoped>
.manual {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.tabs {
  display: flex;
  gap: 6px;
}
.tab {
  flex: 1;
  min-height: var(--tap);
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-control);
  background: var(--bg);
  color: var(--text);
  font: inherit;
  font-weight: 500;
}
.tab[aria-pressed='true'] {
  background: var(--accent);
  border-color: var(--accent);
  color: var(--on-accent);
}
.tab:disabled {
  opacity: 0.6;
}
.status {
  color: var(--text-muted);
  margin: 0;
}
.empty {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.actions {
  display: flex;
  gap: 10px;
  justify-content: flex-end;
}
p.err {
  margin: 0;
}
</style>
