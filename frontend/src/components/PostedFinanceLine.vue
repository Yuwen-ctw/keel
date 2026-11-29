<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { ApiError } from '../lib/api'
import { AmendmentAlreadyApplied, useAmendmentCommit } from '../lib/amendments'
import { useCatalog } from '../lib/catalog'
import type { IncomeLine } from '../lib/financeLines'
import { formatMoney, type Currency } from '../lib/money'
import { errorMessage, showNotice } from '../lib/notice'
import Button from './Button.vue'
import ExpenseForm, { type ExpenseLine } from './ExpenseForm.vue'
import IncomeForm from './IncomeForm.vue'
import Sheet from './Sheet.vue'

// 已入帳的支出或收入（財務紀錄列表的一筆）
export interface PostedLine {
  line_id: string
  date: string
  amount: string
  currency: Currency
  category_id: string
  note: string
  source_type: string
  item?: string
  merchant?: string
  tag_ids?: string[]
  budget_override_id?: string | null
  account_id?: string | null
  basket_account_name?: string
}

// summary：作廢確認時顯示的品項或分類
// refresh：表單已關閉（儲存途中被關掉）後確認才成功時呼叫，讓頁面重新載入；此時元件已卸載，事件送不出去
const props = defineProps<{
  kind: 'expense' | 'income'
  line: PostedLine
  sourceLabel: string
  summary: string
  refresh?: () => void
}>()
const emit = defineEmits<{ saved: []; cancel: [] }>()

const catalog = useCatalog()
const amendment = useAmendmentCommit()
// 表單關閉（取消、點背景、換一筆）時，捨棄確認失敗而保留的草稿
let closed = false
onBeforeUnmount(() => {
  closed = true
  void amendment.abandon().catch(() => {})
})
function done() {
  if (closed) props.refresh?.()
  else emit('saved')
}

const target = computed(() => (props.kind === 'income' ? 'income_line' : 'expense_line'))
const saving = ref(false)
const errors = ref<Record<string, string>>({})

const expenseLine: ExpenseLine = {
  amount: props.line.amount,
  currency: props.line.currency,
  merchant: props.line.merchant ?? '',
  item: props.line.item ?? '',
  note: props.line.note,
  category_id: props.line.category_id,
  tag_ids: [...(props.line.tag_ids ?? [])],
  budget_override_id: props.line.budget_override_id ?? null,
}
const incomeLine: IncomeLine = {
  amount: props.line.amount,
  currency: props.line.currency,
  category_id: props.line.category_id,
  account_id: props.line.account_id ?? null,
  note: props.line.note,
}

const ID_FIELDS = new Set(['category_id', 'account_id', 'budget_override_id'])
// 可為 null 的 ID 欄位：空字串視為 null；文字欄位：沒有值視為空字串
const norm = (k: string, v: unknown) => (ID_FIELDS.has(k) ? (v === '' || v == null ? null : v) : (v ?? ''))
const sortedKey = (ids: unknown) => JSON.stringify([...((ids as string[] | undefined) ?? [])].sort())

// 只放有變更的欄位：金額以數值比較（120 與 120.00 相同），標籤以集合比較
function changes(next: Record<string, unknown>, base: Record<string, unknown>, keys: string[]): Record<string, unknown> {
  const set: Record<string, unknown> = {}
  for (const k of keys) {
    const a = next[k]
    const b = base[k]
    const same =
      k === 'amount' ? Number(a) === Number(b) : k === 'tag_ids' ? sortedKey(a) === sortedKey(b) : norm(k, a) === norm(k, b)
    if (!same) set[k] = k === 'tag_ids' ? a : norm(k, a)
  }
  return set
}

const FIELD = /^amendments\[0\]\.set\.(\w+)/
function fail(e: unknown) {
  if (e instanceof ApiError) {
    const m = FIELD.exec(e.field ?? '')
    errors.value = m ? { [m[1]]: e.message } : { '': e.message }
  } else {
    errors.value = { '': errorMessage(e) }
  }
}

async function run(payload: unknown): Promise<boolean> {
  saving.value = true
  errors.value = {}
  try {
    await amendment.commit('amendment', payload)
    return true
  } catch (e) {
    if (e instanceof AmendmentAlreadyApplied) {
      // 上一次的修改其實已生效：關閉並重新載入，讓使用者看到目前的值再決定是否修改
      showNotice(e.message)
      done()
      return false
    }
    fail(e)
    return false
  } finally {
    saving.value = false
  }
}

async function submit(next: ExpenseLine | IncomeLine) {
  if (saving.value) return
  const set =
    props.kind === 'income'
      ? changes(next, incomeLine, ['amount', 'currency', 'category_id', 'account_id', 'note'])
      : changes(next, expenseLine, ['amount', 'currency', 'merchant', 'item', 'note', 'category_id', 'tag_ids', 'budget_override_id'])
  if (Object.keys(set).length === 0) {
    // 沒有變更：只關閉，不重新載入列表（卸載時會捨棄保留的草稿）
    emit('cancel')
    return
  }
  const payload = { finance: { amendments: [{ target: target.value, target_id: props.line.line_id, action: 'update', set }] } }
  if (await run(payload)) done()
}

const confirmVoid = ref(false)
async function voidLine() {
  if (saving.value) return
  const payload = { finance: { amendments: [{ target: target.value, target_id: props.line.line_id, action: 'void' }] } }
  const ok = await run(payload)
  confirmVoid.value = false
  if (ok) done()
}
</script>

<template>
  <div class="posted">
    <p class="meta">
      <span>{{ line.date }}</span>
      <span>來源：{{ sourceLabel }}</span>
      <span v-if="kind === 'income' && line.basket_account_name">配息來源：{{ line.basket_account_name }}</span>
    </p>
    <IncomeForm
      v-if="kind === 'income'"
      :line="incomeLine"
      :categories="catalog.income.data.value ?? []"
      :accounts="catalog.accounts.data.value ?? []"
      :saving="saving"
      :errors="errors"
      @submit="submit"
      @cancel="emit('cancel')"
    >
      <template #extra>
        <Button variant="secondary" :disabled="saving" @click="confirmVoid = true">作廢</Button>
      </template>
    </IncomeForm>
    <ExpenseForm
      v-else
      :expense="expenseLine"
      :categories="catalog.expense.data.value ?? []"
      :tags="catalog.tag.data.value ?? []"
      :budgets="catalog.budget.data.value ?? []"
      :budgets-loaded="catalog.budget.data.value !== null"
      :saving="saving"
      :errors="errors"
      @submit="submit"
      @cancel="emit('cancel')"
    >
      <template #extra>
        <Button variant="secondary" :disabled="saving" @click="confirmVoid = true">作廢</Button>
      </template>
    </ExpenseForm>
    <Sheet v-model="confirmVoid" :title="kind === 'income' ? '作廢收入' : '作廢支出'">
      <p class="confirm-text">
        確定要作廢這筆{{ kind === 'income' ? '收入' : '支出' }}？<br />
        {{ line.date }} · {{ formatMoney(line.amount, { currency: line.currency }) }} · {{ summary }}
      </p>
      <div class="actions">
        <Button variant="secondary" @click="confirmVoid = false">取消</Button>
        <Button :disabled="saving" @click="voidLine">確認作廢</Button>
      </div>
    </Sheet>
  </div>
</template>

<style scoped>
.posted {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.meta {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.confirm-text {
  margin: 0 0 16px;
  line-height: 1.6;
}
.actions {
  display: flex;
  gap: 10px;
  justify-content: flex-end;
}
</style>
