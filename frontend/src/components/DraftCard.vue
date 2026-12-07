<script setup lang="ts">
import Icon from './Icon.vue'
import { computed, reactive, ref, watch } from 'vue'
import { api, ApiError } from '../lib/api'
import { catalogList, categoryLabel, reloadCatalog, tagName as tagLabel, useCatalog } from '../lib/catalog'
import { formatDate } from '../lib/dates'
import type { Food } from '../lib/diet'
import { formatMoney, formatPrice, type Currency } from '../lib/money'
import { showError } from '../lib/notice'
import { refreshDraftSummary } from '../lib/draftSummary'
import { eventRevision } from '../lib/eventRevision'
import { describeOp, foodUpdateIds, makeFoodNameOf, type SettingsOp, type SettingsPayload } from '../lib/settingsOps'
import { canEditSettings, removeOp, replaceOp } from '../lib/settingsEdit'
import { useItemPanel } from '../lib/itemPanel'
import type { Amendment } from '../lib/amendmentEdit'
import { requestReapply } from '../lib/reapplyQueue'
import { canSaveAsTemplate, editableLines, type Finance } from '../lib/financeLines'
import { useFinanceDisplay } from '../lib/financeDisplay'
import Button from './Button.vue'
import Card from './Card.vue'
import Sheet from './Sheet.vue'
import SaveTemplateSheet from './SaveTemplateSheet.vue'
import FinanceLinesBody from './FinanceLinesBody.vue'
import FinanceLineEditor from './FinanceLineEditor.vue'
import FinanceAmendEditor from './FinanceAmendEditor.vue'
import SettingsFoodDetail from './SettingsFoodDetail.vue'
import SettingsOpEditor from './SettingsOpEditor.vue'
import MealDraftBody from './MealDraftBody.vue'
import MealForm from './MealForm.vue'
import MealAmendEditor from './MealAmendEditor.vue'
import BatchEditBody from './BatchEditBody.vue'
import { batchTitle } from '../lib/batchEdit'
import type { BatchView, DietAmendment, DietPayload, EventDoc as BaseEventDoc } from '../lib/events'

const props = defineProps<{ eventId: string }>()
const emit = defineEmits<{ changed: [e: { id: string; status: string }] }>()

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
const expenseCats = computed(() => catalogList(catalog.expense))
const incomeCats = computed(() => catalogList(catalog.income))
const budgetCats = computed(() => catalogList(catalog.budget))
const tagCats = computed(() => catalogList(catalog.tag))
const { accountName, accountCurrency } = useFinanceDisplay()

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
const isBatch = computed(() => ev.value?.kind === 'batch_edit')
const revision = computed<Revision | null>(() =>
  ev.value?.kind === 'snapshot_revision' ? (ev.value.payload?.analytics ?? null) : null,
)
const isRevision = computed(() => ev.value?.kind === 'snapshot_revision')
const isSettings = computed(() => ev.value?.kind === 'settings_change')
const isMeal = computed(() => ev.value?.kind === 'meal' || ev.value?.kind === 'meal_amendment')
const mealEntries = computed(() => (ev.value?.kind === 'meal' ? (ev.value.payload?.diet?.entries ?? []) : []))
const settings = computed<SettingsPayload>(() => ev.value?.payload?.settings ?? { ops: [] })
interface SettingsRow { key: string; text: string; op: SettingsOp; expandable: boolean }
const settingsRows = computed<SettingsRow[]>(() =>
  settings.value.ops.map((op: SettingsOp, i) => ({
    key: String(i),
    text: describeOp(op, settings.value, i),
    op,
    expandable: (op.op === 'food_create' || op.op === 'food_update') && !!op.food,
  })),
)
const expandedRows = ref<Record<string, boolean>>({})
// 設定變更中 food_update 讀到的目前食品，收合再展開不重讀
const foodCache = reactive(new Map<string, Food | null>())
const statusText = computed<Record<string, string>>(() => ({
  draft: '待確認',
  confirmed: isRevision.value ? '已更新' : isSettings.value || isBatch.value ? '已套用' : '已入帳',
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
  if (k === 'batch_edit') return batchTitle((finance.value as unknown as Partial<BatchView>).rows ?? [])
  const base = k === 'amendment' ? '修改提案' : k === 'salary' ? '薪資草稿' : lineTitle(finance.value)
  return `${base} · ${ev.value ? formatDate(ev.value.occurred_on) : ''}`
})

function tagName(id: string): string {
  return tagLabel(tagCats.value, id)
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
  if (key === 'amount' && target === 'balance_snapshot') return formatMoney(String(v), { currency: accountCurrency(accountId) })
  if (key === 'amount_from' || key === 'amount_to') return formatMoney(String(v), { currency: accountCurrency(accountId) })
  if (MONEY_KEYS.has(key)) return formatMoney(String(v))
  if (key === 'category_id')
    return categoryLabel(target === 'income_line' ? incomeCats.value : expenseCats.value, String(v))
  if (key === 'account_id' || key === 'basket_account_id') return accountName(String(v))
  if (key === 'budget_override_id' || key === 'budget_id') return categoryLabel(budgetCats.value, String(v))
  if (key === 'tag_ids' && Array.isArray(v)) return tagCats.value ? v.map((x) => tagName(String(x))).join('、') || '—' : ''
  return String(v)
}

interface AmendRow {
  key: string
  label: string
  voided: boolean
  changes: string[]
}
// 修改前內容：草稿為目標目前的值（current），已確認為修改紀錄中的值（before）
const priorOf = (a: Amendment): Record<string, unknown> => a.current ?? a.before ?? {}
// 修改提案金額的幣別：支出、收入看明細的 currency，預算異動看預算的幣別。
// vals 為要看的那一側（修改前為 priorOf，修改後為 set，沒改的欄位沿用 priorOf）。
function amendCurrency(a: Amendment, vals: Record<string, unknown>): Currency {
  const pick = (k: string) => vals[k] ?? priorOf(a)[k]
  if (a.target === 'budget_entry')
    return catalog.budget.data.value?.find((c) => c.id === String(pick('budget_id') ?? ''))?.currency === 'USD' ? 'USD' : 'TWD'
  return pick('currency') === 'USD' ? 'USD' : 'TWD'
}
const amendRows = computed<AmendRow[]>(() =>
  ((finance.value.amendments ?? []) as Amendment[]).map((a, i) => {
    const label = TARGET_LABEL[a.target] ?? a.target
    const before = priorOf(a)
    if (a.action === 'void') {
      const parts = [before.merchant, before.item].filter(Boolean).map(String)
      const amt = before.amount !== undefined ? fmtValue(a.target, 'amount', before.amount, String(before.account_id ?? ''), amendCurrency(a, before)) : ''
      return { key: `${i}`, label, voided: true, changes: [[...parts, amt].filter(Boolean).join(' ')] }
    }
    const set = a.set ?? {}
    const curBefore = amendCurrency(a, before)
    const curAfter = amendCurrency(a, set)
    // 轉帳金額的幣別依轉出、轉入帳戶；其餘依明細的帳戶
    const acctOf = (k: string) =>
      String(
        (k === 'amount_from' ? before.from_account_id : k === 'amount_to' ? before.to_account_id : before.account_id ?? set.account_id) ?? '',
      )
    return {
      key: `${i}`,
      label,
      voided: false,
      changes: Object.keys(set).map(
        (k) =>
          `${FIELD_LABEL[k] ?? k}：${fmtValue(a.target, k, before[k], acctOf(k), curBefore)} → ${fmtValue(a.target, k, set[k], acctOf(k), curAfter)}`,
      ),
    }
  }),
)

async function sync(next: 'confirmed' | 'discarded'): Promise<void> {
  if (ev.value) ev.value = { ...ev.value, status: next }
  await refreshDraftSummary()
  emit('changed', { id: props.eventId, status: next })
}

const actionError = ref('')

async function act(path: 'confirm' | 'discard'): Promise<void> {
  if (busy.value) return
  busy.value = true
  actionError.value = ''
  try {
    await api('POST', `/v1/events/${props.eventId}/${path}`)
    // 設定變更確認後，修改過的食物排入全域詢問：有紀錄使用時逐一詢問是否套用新的營養數值
    const foodIds = path === 'confirm' && isSettings.value ? foodUpdateIds(settings.value) : []
    if (path === 'confirm' && isSettings.value) reloadCatalog()
    // 卡片可能在 sync 後被移出列表（草稿頁），先排入佇列
    if (foodIds.length > 0) void requestReapply(foodIds)
    await sync(path === 'confirm' ? 'confirmed' : 'discarded')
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
    } else if (isBatch.value && e instanceof ApiError && e.code === 'invalid') {
      // 批次修改確認時某列已不能套用（整批不套用）：重新讀取讓該列標示原因，訊息顯示在卡片內
      actionError.value = e.message
      await load()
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

// 存成範本
const savingTemplate = ref(false)
const canTemplate = computed(() => !!ev.value && canSaveAsTemplate(ev.value))

// 修改
const editing = ref(false)
const editIndex = ref(0)
// 卡片自己的儲存中，加上逐項面板的儲存中，一起停用確認與捨棄
const ownSaving = ref(false)
const saving = computed(() => ownSaving.value || opPanel.saving.value || amendPanel.saving.value)
const editError = ref<ApiError | null>(null)
const canEdit = computed(
  () => !isAmendment.value && !isRevision.value && !isSettings.value && !isBatch.value && editableLines(finance.value).length > 0,
)
const canEditMeal = computed(() => mealEntries.value.length > 0)

async function putPayload(payload: Record<string, unknown>) {
  const cur = ev.value
  if (!cur || saving.value) return
  ownSaving.value = true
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
    ownSaving.value = false
  }
}

// 批次修改的勾選即時寫回：成功後重新讀取；失敗時內容不變（勾選維持原狀），訊息顯示在卡片內
async function putBatch(payload: Record<string, unknown>) {
  const cur = ev.value
  if (!cur || busy.value || saving.value) return
  ownSaving.value = true
  actionError.value = ''
  try {
    await api('PUT', `/v1/events/${props.eventId}`, {
      kind: cur.kind,
      occurred_on: cur.occurred_on,
      note: cur.note,
      source: cur.source,
      payload,
    })
    await load()
    await refreshDraftSummary()
    emit('changed', { id: props.eventId, status: ev.value?.status ?? 'draft' })
  } catch (e) {
    if (e instanceof ApiError) {
      actionError.value = e.message
      // 草稿已被取代或已不是草稿：重新讀取顯示目前內容
      if (e.code === 'conflict') await load()
    } else {
      showError(e)
    }
  } finally {
    ownSaving.value = false
  }
}

async function mealSaved() {
  editing.value = false
  await load()
  await refreshDraftSummary()
  emit('changed', { id: props.eventId, status: ev.value?.status ?? 'draft' })
}

function openEdit() {
  editError.value = null
  editIndex.value = 0
  editing.value = true
}

// 設定變更逐項修改：每次開啟以新的 key 重新掛載編輯器
const canEditOps = computed(() => ev.value?.status === 'draft' && isSettings.value && canEditSettings(settings.value))
const opPanel = useItemPanel({
  eventId: () => props.eventId,
  ev,
  items: () => settings.value.ops,
  load,
  onChanged: (status) => emit('changed', { id: props.eventId, status }),
})
const { open: opOpen, index: opIndex, key: opKey, error: opError, removed: opErrorRemoved, setOpen: setOpOpen } = opPanel

function openOp(i: number) {
  if (busy.value) return
  opPanel.openAt(i)
}

// settings 只送 ops（names、refs、applied 是讀取時附上的顯示資料）
async function putSettings(ops: SettingsOp[], removed: boolean): Promise<void> {
  const cur = ev.value
  if (!cur) return
  await opPanel.put({ ...cur.payload, settings: { ops } }, removed)
  // 移除請求結束後面板已關閉（成功，或草稿內容已變動而未送出／已非草稿）：項次已對不上，清掉以項次為鍵的展開狀態
  if (removed && !opOpen.value) expandedRows.value = {}
}

function saveOp(op: SettingsOp) {
  void putSettings(replaceOp(settings.value.ops, opIndex.value, op), false)
}
function removeCurrentOp() {
  void putSettings(removeOp(settings.value.ops, opIndex.value), true)
}

// 修改提案逐項修改（財務與飲食共用一個面板）：項目只送輸入欄位（current、preview、before 是讀取時附上的顯示資料）
const isMealAmend = computed(() => ev.value?.kind === 'meal_amendment')
const canEditAmends = computed(() => ev.value?.status === 'draft' && isAmendment.value)
const amendItems = computed(() => (finance.value.amendments ?? []) as Amendment[])
const mealAmendItems = computed<DietAmendment[]>(() => ev.value?.payload?.diet?.amendments ?? [])
const amendPanel = useItemPanel({
  eventId: () => props.eventId,
  ev,
  items: () => (isMealAmend.value ? mealAmendItems.value : (finance.value.amendments ?? [])),
  load,
  onChanged: (status) => emit('changed', { id: props.eventId, status }),
})
const { open: amendOpen, index: amendIndex, key: amendKey, error: amendError, removed: amendErrorRemoved, setOpen: setAmendOpen } = amendPanel
const amendCurrent = computed(() => amendItems.value[amendIndex.value])
const mealAmendCurrent = computed(() => mealAmendItems.value[amendIndex.value])

function openAmend(i: number) {
  if (busy.value) return
  amendPanel.openAt(i)
}
function describeAmend(j: number): string | null {
  const a = amendItems.value[j]
  return a ? (TARGET_LABEL[a.target] ?? a.target) : null
}
// 飲食修改提案的錯誤只加項次，不加描述
const describeMealAmend = () => null
// 整份 payload 寫回：財務只送 amendments；飲食沿用 diet 的其他欄位，只替換 amendments
async function putAmendList(amendments: object[], removed: boolean): Promise<void> {
  const cur = ev.value
  if (!cur) return
  const payload = isMealAmend.value
    ? { ...cur.payload, diet: { ...cur.payload?.diet, amendments } }
    : { ...cur.payload, finance: { amendments } }
  await amendPanel.put(payload, removed)
}
const financeInput = (a: Amendment) => ({ target: a.target, target_id: a.target_id, action: a.action, set: a.set })
const mealInput = (a: DietAmendment) => ({ target_id: a.target_id, set: a.set, void: a.void })
function saveAmend(set: Record<string, unknown>) {
  const at = amendIndex.value
  void putAmendList(
    isMealAmend.value
      ? mealAmendItems.value.map((a, i) => mealInput(i === at ? { ...a, set } : a))
      : amendItems.value.map((a, i) => financeInput(i === at ? { ...a, set } : a)),
    false,
  )
}
function removeAmend() {
  const at = amendIndex.value
  void putAmendList(
    isMealAmend.value
      ? mealAmendItems.value.filter((_, i) => i !== at).map(mealInput)
      : amendItems.value.filter((_, i) => i !== at).map(financeInput),
    true,
  )
}

async function save(v: { finance: Finance; occurred_on: string | null }) {
  if (!ev.value || saving.value) return
  ownSaving.value = true
  editError.value = null
  const cur = ev.value
  try {
    await api('PUT', `/v1/events/${props.eventId}`, {
      kind: cur.kind,
      occurred_on: v.occurred_on ?? cur.occurred_on,
      note: cur.note,
      source: cur.source,
      payload: { ...cur.payload, finance: v.finance },
    })
    editing.value = false
    await load()
    await refreshDraftSummary()
    emit('changed', { id: props.eventId, status: ev.value?.status ?? 'draft' })
  } catch (e) {
    if (e instanceof ApiError) {
      editError.value = e
    } else {
      showError(e)
    }
  } finally {
    ownSaving.value = false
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
          <li v-for="(r, i) in settingsRows" :key="r.key" class="row">
            <div class="row-head">
              <button
                v-if="r.expandable"
                type="button"
                class="row-toggle"
                :aria-expanded="!!expandedRows[r.key]"
                @click="expandedRows[r.key] = !expandedRows[r.key]"
              >
                <span class="change">{{ r.text }}</span>
                <Icon name="down" size="sm" class="chev" :class="{ on: expandedRows[r.key] }" />
              </button>
              <span v-else class="change grow">{{ r.text }}</span>
              <Button v-if="canEditOps" variant="secondary" :disabled="busy || saving" @click="openOp(i)">修改</Button>
            </div>
            <SettingsFoodDetail
              v-if="r.expandable && expandedRows[r.key]"
              :op="r.op"
              :status="ev.status"
              :food-name="makeFoodNameOf(settings)"
              :cache="foodCache"
            />
          </li>
        </ul>
        <p v-if="ev.note" class="note">{{ ev.note }}</p>
      </template>

      <template v-else-if="isMeal">
        <MealDraftBody
          :event="ev"
          :editable="ev.status === 'draft' && !saving"
          :editable-amendments="!busy && !saving"
          @update="putPayload"
          @edit-amendment="openAmend"
        />
        <p v-if="ev.note" class="note">{{ ev.note }}</p>
      </template>

      <template v-else-if="isBatch">
        <BatchEditBody :event="ev" :editable="ev.status === 'draft' && !busy && !saving" @update="putBatch" />
        <p v-if="ev.note" class="note">{{ ev.note }}</p>
      </template>

      <template v-else-if="isAmendment">
        <ul class="rows">
          <li v-for="(r, i) in amendRows" :key="r.key" class="row">
            <div class="row-head">
              <span class="tag-label grow">{{ r.label }}{{ r.voided ? ' · 作廢' : '' }}</span>
              <Button v-if="canEditAmends && amendItems[i]?.current && (amendItems.length > 1 || amendItems[i].action !== 'void')" variant="secondary" :disabled="busy || saving" @click="openAmend(i)">修改</Button>
            </div>
            <template v-if="r.voided">
              <del class="strike">{{ r.changes[0] }}</del>
            </template>
            <template v-else>
              <span v-for="(c, ci) in r.changes" :key="ci" class="change">{{ c }}</span>
            </template>
          </li>
        </ul>
      </template>

      <template v-else>
        <FinanceLinesBody :finance="finance" :delta-only="ev.status === 'discarded'" />
        <p v-if="ev.note" class="note">{{ ev.note }}</p>
      </template>

      <p v-if="actionError" class="err" role="alert">{{ actionError }}</p>
      <div v-if="ev.status === 'draft'" class="actions">
        <Button :disabled="busy || saving" @click="act('confirm')">{{ isRevision ? '確認更新' : isSettings || isBatch ? '確認套用' : '確認入帳' }}</Button>
        <Button v-if="canEdit || (ev.kind === 'meal' && canEditMeal)" variant="secondary" :disabled="busy" @click="openEdit">修改</Button>
        <Button v-if="canTemplate" variant="secondary" :disabled="busy" @click="savingTemplate = true">存成範本</Button>
        <Button variant="danger" :disabled="busy || saving" @click="confirmDiscard = true">捨棄</Button>
      </div>
    </template>

    <Sheet v-model="confirmDiscard" title="捨棄這筆草稿？">
      <p class="muted">捨棄後不會入帳，也無法復原。</p>
      <div class="sheet-actions">
        <Button variant="secondary" @click="confirmDiscard = false">取消</Button>
        <Button variant="danger" @click="discard">確定捨棄</Button>
      </div>
    </Sheet>

    <SaveTemplateSheet v-if="ev && canTemplate" v-model="savingTemplate" :event="ev" />

    <Sheet v-if="isSettings" :model-value="opOpen" title="修改設定變更" @update:model-value="setOpOpen">
      <SettingsOpEditor
        v-if="opOpen && settings.ops[opIndex]"
        :key="opKey"
        :payload="settings"
        :index="opIndex"
        :busy="saving"
        :error="opError"
        :removed="opErrorRemoved"
        @save="saveOp"
        @remove="removeCurrentOp"
        @cancel="setOpOpen(false)"
      />
    </Sheet>

    <Sheet v-if="isMealAmend" :model-value="amendOpen" title="修改提案項目" @update:model-value="setAmendOpen">
      <MealAmendEditor
        v-if="amendOpen && mealAmendCurrent"
        :key="amendKey"
        :amendment="mealAmendCurrent"
        :count="mealAmendItems.length"
        :index="amendIndex"
        :busy="saving"
        :error="amendError"
        :removed="amendErrorRemoved"
        :describe="describeMealAmend"
        @save="saveAmend"
        @remove="removeAmend"
        @cancel="setAmendOpen(false)"
      />
    </Sheet>

    <Sheet v-if="isAmendment" :model-value="amendOpen" title="修改提案項目" @update:model-value="setAmendOpen">
      <FinanceAmendEditor
        v-if="amendOpen && amendCurrent"
        :key="amendKey"
        :amendment="amendCurrent"
        :count="amendItems.length"
        :index="amendIndex"
        :busy="saving"
        :error="amendError"
        :removed="amendErrorRemoved"
        :describe="describeAmend"
        :summary="amendRows[amendIndex]?.voided ? amendRows[amendIndex].changes[0] : undefined"
        @save="saveAmend"
        @remove="removeAmend"
        @cancel="setAmendOpen(false)"
      />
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
        <FinanceLineEditor
          :finance="finance"
          :occurred-on="ev.occurred_on"
          :saving="saving"
          :error="editError"
          @submit="save"
          @cancel="editing = false"
        />
      </template>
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
  font-size: var(--fs-md);
  font-weight: 600;
  color: var(--text-muted);
}
.pill {
  padding: 2px 10px;
  border-radius: var(--radius-tag);
  font-size: var(--fs-sm);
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
  font-size: var(--fs-2xl);
  font-weight: 700;
  white-space: nowrap;
}
.note {
  margin-top: 8px;
  font-size: var(--fs-body-sm);
  color: var(--text-muted);
  overflow-wrap: anywhere;
}
.err {
  margin-top: 10px;
  color: var(--danger);
  font-size: var(--fs-md);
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
.row-head {
  display: flex;
  align-items: center;
  gap: 8px;
}
.grow {
  flex: 1;
  min-width: 0;
}
.row-toggle {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
  flex: 1;
  min-width: 0;
  padding: 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.chev {
  color: var(--text-muted);
  transition: transform 0.15s;
}
.chev.on {
  transform: rotate(180deg);
}
.tag-label {
  font-size: var(--fs-sm);
  font-weight: 600;
  color: var(--text-muted);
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
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 14px;
}
.actions > :first-child {
  flex: 1 0 auto;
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
