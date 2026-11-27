<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, ApiError } from '../lib/api'
import { categoryLabel, reloadCatalog, useCatalog } from '../lib/catalog'
import { formatDate } from '../lib/dates'
import { formatMoney, formatPrice, type Currency } from '../lib/money'
import { showError } from '../lib/notice'
import { refreshDraftSummary } from '../lib/draftSummary'
import { eventRevision } from '../lib/eventRevision'
import { describeDefinition, describeOp, type SettingsOp, type SettingsPayload } from '../lib/settingsOps'
import Button from './Button.vue'
import Card from './Card.vue'
import Sheet from './Sheet.vue'
import ExpenseForm, { type ExpenseLine } from './ExpenseForm.vue'
import MealDraftBody from './MealDraftBody.vue'
import MealForm from './MealForm.vue'
import ReapplyPrompt from './ReapplyPrompt.vue'
import type { DietPayload, EventDoc as BaseEventDoc } from '../lib/events'

const props = defineProps<{ eventId: string }>()
const emit = defineEmits<{ changed: [e: { id: string; status: string }] }>()

interface Amendment {
  target: string
  target_id: string
  action: 'update' | 'void' | string
  set?: Record<string, unknown>
  current?: Record<string, unknown>
}
interface Finance {
  expenses?: ExpenseLine[]
  incomes?: { amount: string; currency?: Currency; note?: string }[]
  budget_entries?: { amount: string; currency?: Currency; kind: string; note?: string }[]
  transfers?: { from_account_id: string; to_account_id: string; amount_from: string }[]
  balances?: { account_id: string; amount: string }[]
  trades?: {
    account_id: string; symbol?: string; name?: string; asset_class?: string; new_instrument?: boolean
    quantity: string; price: string; fee?: string; tax?: string; note?: string
  }[]
  amendments?: Amendment[]
}
interface RevisionItemDiff {
  label: string
  account_id: string | null
  before: string | null
  after: string | null
  change: string
}
interface Revision {
  date: string
  before: { net_worth: string }
  after: { net_worth: string }
  change: string
  diff: RevisionItemDiff[]
}
type EventDoc = BaseEventDoc<Record<string, unknown> & { finance?: Finance; analytics?: Revision; settings?: SettingsPayload; diet?: DietPayload }>

const catalog = useCatalog()
const expenseCats = computed(() => catalog.expense.data.value ?? [])
const incomeCats = computed(() => catalog.income.data.value ?? [])
const budgetCats = computed(() => catalog.budget.data.value ?? [])
const tagCats = computed(() => catalog.tag.data.value ?? [])
const accounts = computed(() => catalog.accounts.data.value ?? [])

const ev = ref<EventDoc | null>(null)
const failed = ref(false)
const busy = ref(false)

async function load(): Promise<boolean> {
  const id = props.eventId
  try {
    const res = await api<EventDoc>('GET', `/v1/events/${id}`)
    if (id === props.eventId) {
      ev.value = res
      failed.value = false
    }
    return true
  } catch {
    if (id === props.eventId && !ev.value) failed.value = true
    return false
  }
}
// 事件 id 改變、或其他訊息取代／捨棄了這個事件（版本號遞增）時重新讀取
watch([() => props.eventId, () => eventRevision[props.eventId]], load, { immediate: true })

const finance = computed<Finance>(() => ev.value?.payload?.finance ?? {})
const isAmendment = computed(() => ev.value?.kind === 'amendment')
const revision = computed<Revision | null>(() =>
  ev.value?.kind === 'snapshot_revision' ? (ev.value.payload?.analytics ?? null) : null,
)
const isRevision = computed(() => ev.value?.kind === 'snapshot_revision')
const isSettings = computed(() => ev.value?.kind === 'settings_change')
const isMeal = computed(() => ev.value?.kind === 'meal' || ev.value?.kind === 'meal_amendment')
const mealEntries = computed(() => (ev.value?.kind === 'meal' ? (ev.value.payload?.diet?.entries ?? []) : []))
const settings = computed<SettingsPayload>(() => ev.value?.payload?.settings ?? { ops: [] })
interface SettingsRow { key: string; text: string; detail: string[] }
const settingsRows = computed<SettingsRow[]>(() =>
  settings.value.ops.map((op: SettingsOp, i) => ({
    key: String(i),
    text: describeOp(op, settings.value),
    detail:
      (op.op === 'metric_create' || op.op === 'metric_update') && op.definition
        ? describeDefinition(op.definition, settings.value, accountName)
        : [],
  })),
)
const statusText = computed<Record<string, string>>(() => ({
  draft: '待確認',
  confirmed: isRevision.value ? '已更新' : isSettings.value ? '已套用' : '已入帳',
  discarded: '已捨棄',
}))
// 標題依明細種類：只有支出為支出草稿、只有收入為收入草稿，其他或混合為草稿
function lineTitle(f: Finance): string {
  const kinds = (['expenses', 'incomes', 'budget_entries', 'transfers', 'balances', 'trades'] as const).filter(
    (k) => (f[k]?.length ?? 0) > 0,
  )
  if (kinds.length === 1 && kinds[0] === 'expenses') return '支出草稿'
  if (kinds.length === 1 && kinds[0] === 'incomes') return '收入草稿'
  return '草稿'
}
const headTitle = computed(() => {
  const k = ev.value?.kind
  if (k === 'meal' || k === 'meal_amendment')
    return `${k === 'meal' ? '飲食紀錄' : '飲食修改提案'} · ${ev.value ? formatDate(ev.value.occurred_on) : ''}`
  if (k === 'settings_change') return `設定變更 · ${ev.value ? formatDate(ev.value.occurred_on) : ''}`
  if (k === 'snapshot_revision') return `快照修正 · ${revision.value ? formatDate(revision.value.date) : ''}`
  const base = k === 'amendment' ? '修改提案' : k === 'salary' ? '薪資草稿' : lineTitle(finance.value)
  return `${base} · ${ev.value ? formatDate(ev.value.occurred_on) : ''}`
})

function accountName(id: string): string {
  return accounts.value.find((a) => a.id === id)?.name ?? '帳戶'
}
// 帳戶幣別（TWD／USD）；找不到帳戶時以 TWD 顯示
function accountCurrency(id: string): 'TWD' | 'USD' {
  return accounts.value.find((a) => a.id === id)?.currency === 'USD' ? 'USD' : 'TWD'
}
function acctMoney(amount: string, accountId: string): string {
  return formatMoney(amount, { currency: accountCurrency(accountId) })
}
function acctPrice(price: string, accountId: string): string {
  return formatPrice(price, { currency: accountCurrency(accountId) })
}
function tagName(id: string): string {
  return tagCats.value.find((t) => t.id === id)?.name ?? id
}

const TARGET_LABEL: Record<string, string> = {
  expense_line: '支出',
  income_line: '收入',
  budget_entry: '預算異動',
  transfer: '轉移',
  balance_snapshot: '餘額',
  investment_trade: '投資交易',
}
const FIELD_LABEL: Record<string, string> = {
  amount: '金額',
  merchant: '店家',
  item: '品項',
  note: '備註',
  category_id: '分類',
  tag_ids: '標籤',
  amount_from: '轉出金額',
  amount_to: '轉入金額',
  quantity: '數量',
  price: '價格',
  fee: '手續費',
  tax: '稅',
  kind: '類型',
  account_id: '帳戶',
  basket_account_id: '配息帳戶',
  budget_override_id: '預算',
  budget_id: '預算',
  fx_rate: '匯率',
  currency: '幣別',
}
const MONEY_KEYS = new Set(['amount', 'amount_from', 'amount_to', 'price', 'fee', 'tax'])

function fmtValue(target: string, key: string, v: unknown, accountId = '', currency: Currency = 'TWD'): string {
  if (v === null || v === undefined || v === '') return '—'
  if (key === 'price' || (target === 'investment_trade' && (key === 'fee' || key === 'tax')))
    return formatPrice(String(v), { currency: accountCurrency(accountId) })
  if (key === 'amount' && (target === 'expense_line' || target === 'income_line' || target === 'budget_entry'))
    return formatMoney(String(v), { currency })
  if (MONEY_KEYS.has(key)) return formatMoney(String(v))
  if (key === 'category_id')
    return categoryLabel(target === 'income_line' ? incomeCats.value : expenseCats.value, String(v))
  if (key === 'account_id' || key === 'basket_account_id') return accountName(String(v))
  if (key === 'budget_override_id' || key === 'budget_id') return categoryLabel(budgetCats.value, String(v))
  if (key === 'tag_ids' && Array.isArray(v)) return v.map((x) => tagName(String(x))).join('、') || '—'
  return String(v)
}

interface AmendRow {
  key: string
  label: string
  voided: boolean
  changes: string[]
}
// 修改提案金額的幣別：支出、收入看明細的 currency，預算異動看預算的幣別。
// vals 為要看的那一側（修改前為 current，修改後為 set，沒改的欄位沿用 current）。
function amendCurrency(a: Amendment, vals: Record<string, unknown>): Currency {
  const pick = (k: string) => vals[k] ?? a.current?.[k]
  if (a.target === 'budget_entry')
    return budgetCats.value.find((c) => c.id === String(pick('budget_id') ?? ''))?.currency === 'USD' ? 'USD' : 'TWD'
  return pick('currency') === 'USD' ? 'USD' : 'TWD'
}
const amendRows = computed<AmendRow[]>(() =>
  (finance.value.amendments ?? []).map((a, i) => {
    const label = TARGET_LABEL[a.target] ?? a.target
    const before = a.current ?? {}
    if (a.action === 'void') {
      const parts = [before.merchant, before.item].filter(Boolean).map(String)
      const amt = before.amount !== undefined ? fmtValue(a.target, 'amount', before.amount, '', amendCurrency(a, before)) : ''
      return { key: `${i}`, label, voided: true, changes: [[...parts, amt].filter(Boolean).join(' ')] }
    }
    const set = a.set ?? {}
    const acct = String(a.current?.account_id ?? set.account_id ?? '')
    const curBefore = amendCurrency(a, before)
    const curAfter = amendCurrency(a, set)
    return {
      key: `${i}`,
      label,
      voided: false,
      changes: Object.keys(set).map(
        (k) =>
          `${FIELD_LABEL[k] ?? k}：${fmtValue(a.target, k, before[k], acct, curBefore)} → ${fmtValue(a.target, k, set[k], acct, curAfter)}`,
      ),
    }
  }),
)

// 投資交易的標的：代號 名稱（新標的・股票）；沒有代號時省略，沒有名稱時只顯示代號
function tradeSymbol(x: { symbol?: string; name?: string; asset_class?: string; new_instrument?: boolean }): string {
  if (!x.symbol) return ''
  return `${x.symbol}${x.name ? ` ${x.name}` : ''}（${x.new_instrument ? '新標的・' : ''}${x.asset_class === 'bond' ? '債券' : '股票'}）`
}

const otherLines = computed<string[]>(() => {
  const f = finance.value
  const out: string[] = []
  for (const x of f.incomes ?? []) out.push(`收入 ${formatMoney(x.amount, { currency: x.currency })}${x.note ? ' · ' + x.note : ''}`)
  for (const x of f.budget_entries ?? []) out.push(`預算異動 ${formatMoney(x.amount, { currency: x.currency })}${x.note ? ' · ' + x.note : ''}`)
  for (const x of f.transfers ?? [])
    out.push(`轉移 ${accountName(x.from_account_id)} → ${accountName(x.to_account_id)} ${acctMoney(x.amount_from, x.from_account_id)}`)
  for (const x of f.balances ?? []) out.push(`餘額 ${accountName(x.account_id)} ${acctMoney(x.amount, x.account_id)}`)
  for (const x of f.trades ?? []) out.push(`投資交易 ${tradeSymbol(x)}${x.quantity} × ${acctPrice(x.price, x.account_id)}${x.fee ? ' · 手續費 ' + acctPrice(x.fee, x.account_id) : ''}${x.tax ? ' · 稅 ' + acctPrice(x.tax, x.account_id) : ''}${x.note ?' · ' + x.note : ''}`)
  return out
})

async function sync(next: 'confirmed' | 'discarded'): Promise<void> {
  if (ev.value) ev.value = { ...ev.value, status: next }
  await refreshDraftSummary()
  emit('changed', { id: props.eventId, status: next })
}

const actionError = ref('')
// 設定變更確認後，修改過的食物若有紀錄使用，逐一詢問是否套用新的營養數值
const reapplyIds = ref<string[]>([])

async function act(path: 'confirm' | 'discard'): Promise<void> {
  if (busy.value) return
  busy.value = true
  actionError.value = ''
  try {
    await api('POST', `/v1/events/${props.eventId}/${path}`)
    const foodIds =
      path === 'confirm' && isSettings.value
        ? [...new Set(settings.value.ops.filter((op) => op.op === 'food_update' && op.id).map((op) => op.id!))]
        : []
    if (path === 'confirm' && isSettings.value) reloadCatalog()
    await sync(path === 'confirm' ? 'confirmed' : 'discarded')
    if (foodIds.length > 0) reapplyIds.value = foodIds
  } catch (e) {
    if (e instanceof ApiError && e.code === 'conflict') {
      // conflict 不一定代表已不是草稿（例如修改目標已被作廢）：重新讀取確認
      const ok = await load()
      if (ok && ev.value && ev.value.status !== 'draft') {
        await refreshDraftSummary()
        emit('changed', { id: props.eventId, status: ev.value.status })
      } else {
        actionError.value = e.message
      }
    } else if (isSettings.value && e instanceof ApiError && e.code === 'invalid') {
      // 設定變更確認失敗（422）：訊息指出哪一項有問題，顯示在卡片內
      actionError.value = e.message
    } else {
      showError(e)
    }
  } finally {
    busy.value = false
  }
}

const confirmDiscard = ref(false)
async function discard() {
  confirmDiscard.value = false
  await act('discard')
}

// 修改
const editing = ref(false)
const editIndex = ref(0)
const saving = ref(false)
const fieldErrors = ref<Record<string, string>>({})
const expenses = computed(() => finance.value.expenses ?? [])
const canEdit = computed(() => !isAmendment.value && !isRevision.value && !isSettings.value && expenses.value.length > 0)
const canEditMeal = computed(() => mealEntries.value.length > 0)

async function putPayload(payload: Record<string, unknown>) {
  const cur = ev.value
  if (!cur || saving.value) return
  saving.value = true
  try {
    await api('PUT', `/v1/events/${props.eventId}`, {
      kind: cur.kind,
      occurred_on: cur.occurred_on,
      note: cur.note,
      source: cur.source,
      payload,
    })
    await mealSaved()
  } catch (e) {
    showError(e)
  } finally {
    saving.value = false
  }
}

async function mealSaved() {
  editing.value = false
  await load()
  await refreshDraftSummary()
  emit('changed', { id: props.eventId, status: ev.value?.status ?? 'draft' })
}

function openEdit() {
  fieldErrors.value = {}
  editIndex.value = 0
  editing.value = true
}

async function save(v: { expense: ExpenseLine; occurred_on: string }) {
  if (!ev.value || saving.value) return
  saving.value = true
  fieldErrors.value = {}
  const list = expenses.value.map((x, i) => (i === editIndex.value ? v.expense : x))
  const cur = ev.value
  try {
    await api('PUT', `/v1/events/${props.eventId}`, {
      kind: cur.kind,
      occurred_on: v.occurred_on,
      note: cur.note,
      source: cur.source,
      payload: { ...cur.payload, finance: { ...finance.value, expenses: list } },
    })
    editing.value = false
    await load()
    await refreshDraftSummary()
    emit('changed', { id: props.eventId, status: ev.value?.status ?? 'draft' })
  } catch (e) {
    if (e instanceof ApiError) {
      const m = /expenses\[(\d+)\]\.(\w+)$/.exec(e.field ?? '')
      if (m && Number(m[1]) === editIndex.value) fieldErrors.value = { [m[2]]: e.message }
      else if (e.field === 'occurred_on') fieldErrors.value = { occurred_on: e.message }
      else fieldErrors.value = { '': e.message }
    } else {
      showError(e)
    }
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <Card outlined as="article" class="draft" data-testid="draft-slot">
    <p v-if="!ev" class="muted">{{ failed ? '無法讀取事件' : '讀取中…' }}</p>
    <template v-else>
      <header class="head">
        <span class="title">{{ headTitle }}</span>
        <span class="pill" :class="ev.status">{{ statusText[ev.status] ?? ev.status }}</span>
      </header>

      <template v-if="isRevision">
        <template v-if="revision">
          <div class="main">
            <span class="what">月底淨值</span>
            <span class="amount">{{ formatMoney(revision.after.net_worth) }}</span>
          </div>
          <p class="change">
            {{ formatMoney(revision.before.net_worth) }} → {{ formatMoney(revision.after.net_worth) }}（{{ formatMoney(revision.change, { sign: true }) }}）
          </p>
          <ul class="rows diff">
            <li v-for="(d, i) in revision.diff" :key="i" class="row">
              <span class="tag-label">{{ d.label }}</span>
              <span class="change">
                {{ d.before === null ? '—' : formatMoney(d.before) }} → {{ d.after === null ? '—' : formatMoney(d.after) }}（{{ formatMoney(d.change, { sign: true }) }}）
              </span>
            </li>
          </ul>
        </template>
        <p v-if="ev.note" class="note">{{ ev.note }}</p>
      </template>

      <template v-else-if="isSettings">
        <ul class="rows">
          <li v-for="r in settingsRows" :key="r.key" class="row">
            <span class="change">{{ r.text }}</span>
            <details v-if="r.detail.length" class="def">
              <summary>查看定義</summary>
              <p v-for="(l, j) in r.detail" :key="j" class="line">{{ l }}</p>
            </details>
          </li>
        </ul>
        <p v-if="ev.note" class="note">{{ ev.note }}</p>
      </template>

      <template v-else-if="isMeal">
        <MealDraftBody :event="ev" :editable="ev.status === 'draft' && !saving" @update="putPayload" />
        <p v-if="ev.note" class="note">{{ ev.note }}</p>
      </template>

      <template v-else-if="isAmendment">
        <ul class="rows">
          <li v-for="r in amendRows" :key="r.key" class="row">
            <span class="tag-label">{{ r.label }}{{ r.voided ? ' · 作廢' : '' }}</span>
            <template v-if="r.voided">
              <del class="strike">{{ r.changes[0] }}</del>
            </template>
            <template v-else>
              <span v-for="(c, i) in r.changes" :key="i" class="change">{{ c }}</span>
            </template>
          </li>
        </ul>
      </template>

      <template v-else>
        <div v-for="(x, i) in expenses" :key="i" class="expense">
          <div class="main">
            <span class="what">{{ [x.merchant, x.item].filter(Boolean).join(' · ') || '支出' }}</span>
            <span class="amount">{{ formatMoney(x.amount, { currency: x.currency }) }}</span>
          </div>
          <div class="chips">
            <span class="chip">{{ categoryLabel(expenseCats, x.category_id) }}</span>
            <span v-for="t in x.tag_ids" :key="t" class="chip">{{ tagName(t) }}</span>
            <span v-if="x.budget_override_id" class="chip">預算：{{ categoryLabel(budgetCats, String(x.budget_override_id)) }}</span>
          </div>
          <p v-if="x.note" class="note">{{ x.note }}</p>
        </div>
        <p v-for="(line, i) in otherLines" :key="'o' + i" class="line">{{ line }}</p>
        <p v-if="ev.note" class="note">{{ ev.note }}</p>
      </template>

      <p v-if="actionError" class="err" role="alert">{{ actionError }}</p>
      <div v-if="ev.status === 'draft'" class="actions">
        <Button :disabled="busy" @click="act('confirm')">{{ isRevision ? '確認更新' : isSettings ? '確認套用' : '確認入帳' }}</Button>
        <Button v-if="!isRevision && !isSettings && ev.kind !== 'meal_amendment'" variant="secondary" :disabled="busy" @click="openEdit">修改</Button>
        <Button variant="danger" :disabled="busy" @click="confirmDiscard = true">捨棄</Button>
      </div>
    </template>

    <ReapplyPrompt v-if="isSettings" :food-ids="reapplyIds" />

    <Sheet v-model="confirmDiscard" title="捨棄這筆草稿？">
      <p class="muted">捨棄後不會入帳，也無法復原。</p>
      <div class="sheet-actions">
        <Button variant="secondary" @click="confirmDiscard = false">取消</Button>
        <Button variant="danger" @click="discard">確定捨棄</Button>
      </div>
    </Sheet>

    <Sheet v-model="editing" title="修改草稿">
      <template v-if="ev && ev.kind === 'meal' && canEditMeal">
        <label v-if="mealEntries.length > 1" class="pick">
          <span class="muted">要修改的紀錄</span>
          <select v-model.number="editIndex" aria-label="要修改的紀錄">
            <option v-for="(x, i) in mealEntries" :key="i" :value="i">{{ x.name }}</option>
          </select>
        </label>
        <MealForm
          :key="editIndex"
          mode="draft"
          :entry="mealEntries[editIndex]"
          :event="ev"
          :index="editIndex"
          @saved="mealSaved"
          @cancel="editing = false"
        />
      </template>
      <template v-else-if="canEdit && ev">
        <label v-if="expenses.length > 1" class="pick">
          <span class="muted">要修改的明細</span>
          <select v-model.number="editIndex" aria-label="要修改的明細">
            <option v-for="(x, i) in expenses" :key="i" :value="i">
              {{ [x.merchant, x.item].filter(Boolean).join(' · ') || '支出' }} {{ formatMoney(x.amount, { currency: x.currency }) }}
            </option>
          </select>
        </label>
        <ExpenseForm
          :key="editIndex"
          :expense="expenses[editIndex]"
          :occurred-on="ev.occurred_on"
          :categories="expenseCats"
          :tags="tagCats"
          :saving="saving"
          :errors="fieldErrors"
          @submit="save"
          @cancel="editing = false"
        />
      </template>
      <p v-else class="muted">請在對話中請 AI 修改</p>
    </Sheet>
  </Card>
</template>

<style scoped>
.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 10px;
}
.title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-muted);
}
.pill {
  padding: 2px 10px;
  border-radius: var(--radius-pill);
  font-size: 12px;
  font-weight: 600;
  background: var(--warn-bg);
  color: var(--warn-text);
}
.pill.confirmed {
  background: var(--accent-soft);
  color: var(--accent-strong);
}
.pill.discarded {
  background: var(--bg-subtle);
  color: var(--text-muted);
}
.expense + .expense {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.main {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
}
.what {
  font-weight: 600;
  overflow-wrap: anywhere;
}
.amount {
  font-size: 22px;
  font-weight: 700;
  white-space: nowrap;
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 8px;
}
.chip {
  padding: 2px 10px;
  border-radius: var(--radius-pill);
  background: var(--bg-subtle);
  font-size: 13px;
  color: var(--text-muted);
}
.note,
.line {
  margin-top: 8px;
  font-size: 14px;
  color: var(--text-muted);
  overflow-wrap: anywhere;
}
.err {
  margin-top: 10px;
  color: var(--danger);
  font-size: 13px;
}
.muted {
  color: var(--text-muted);
}
.rows {
  list-style: none;
  padding: 0;
  margin: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.row {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.tag-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-muted);
}
.def summary {
  font-size: 13px;
  color: var(--text-muted);
  cursor: pointer;
}
.strike {
  color: var(--text-muted);
}
.change {
  font-weight: 600;
  overflow-wrap: anywhere;
}
.diff {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.actions {
  display: flex;
  gap: 8px;
  margin-top: 14px;
}
.actions > :first-child {
  flex: 1;
}
.sheet-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 16px;
}
.pick {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-bottom: 14px;
}
.pick select {
  min-height: var(--tap);
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  padding: 0 12px;
  background: var(--bg);
  font: inherit;
}
</style>
