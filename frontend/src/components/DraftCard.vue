<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, ApiError } from '../lib/api'
import { catalogList, reloadCatalog, useCatalog, type Account } from '../lib/catalog'
import { formatDate } from '../lib/dates'
import { draftEntryInput } from '../lib/diet'
import { formatMoney } from '../lib/money'
import { showError } from '../lib/notice'
import { refreshDraftSummary } from '../lib/draftSummary'
import { eventRevision } from '../lib/eventRevision'
import { forgetFoods, loadFood } from '../lib/foodCache'
import { foodUpdateIds, type SettingsOp, type SettingsPayload } from '../lib/settingsOps'
import { canEditSettings, removeOp, replaceOp } from '../lib/settingsEdit'
import { useItemPanel } from '../lib/itemPanel'
import type { Amendment } from '../lib/amendmentEdit'
import { requestReapply } from '../lib/reapplyQueue'
import { canSaveAsTemplate, editableLines, knownInstrument, type Finance } from '../lib/financeLines'
import { batchTitle, setAll, toggle } from '../lib/batchEdit'
import { catalogCtx } from '../lib/items/ctx'
import { cardFoodIds, cardFooter, cardItems, composition, type CardItem } from '../lib/items/events'
import type { ItemCtx } from '../lib/items/types'
import type { BatchView, DietAmendment, DietPayload, EventDoc as BaseEventDoc } from '../lib/events'
import Button from './Button.vue'
import Card from './Card.vue'
import Icon from './Icon.vue'
import ItemRow from './ItemRow.vue'
import Sheet from './Sheet.vue'
import SaveTemplateSheet from './SaveTemplateSheet.vue'
import FinanceLineEditor from './FinanceLineEditor.vue'
import SettingsOpEditor from './SettingsOpEditor.vue'
import MealForm from './MealForm.vue'
import MealAmendEditor from './MealAmendEditor.vue'
import FinanceAmendEditor from './FinanceAmendEditor.vue'

const props = defineProps<{ eventId: string }>()
const emit = defineEmits<{ changed: [e: { id: string; status: string }] }>()

interface Revision {
  date: string
  before: { net_worth: string }
  after: { net_worth: string }
  change: string
}
type EventDoc = BaseEventDoc<
  Record<string, unknown> & { finance?: Finance & Partial<BatchView>; analytics?: Revision; settings?: SettingsPayload; diet?: DietPayload }
>

const catalog = useCatalog()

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
const isRevision = computed(() => ev.value?.kind === 'snapshot_revision')
const revision = computed<Revision | null>(() => (isRevision.value ? (ev.value?.payload?.analytics ?? null) : null))
const isSettings = computed(() => ev.value?.kind === 'settings_change')
const mealEntries = computed(() => (ev.value?.kind === 'meal' ? (ev.value.payload?.diet?.entries ?? []) : []))
const settings = computed<SettingsPayload>(() => ev.value?.payload?.settings ?? { ops: [] })
const batchView = computed<BatchView>(() => ({ target: '', changes: {}, rows: [], ...(finance.value as Partial<BatchView>) }))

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
  const on = ev.value ? formatDate(ev.value.occurred_on) : ''
  if (k === 'meal' || k === 'meal_amendment') return `${k === 'meal' ? '飲食紀錄' : '飲食修改提案'} · ${on}`
  if (k === 'settings_change') return `設定變更 · ${on}`
  if (k === 'snapshot_revision') return `快照修正 · ${revision.value ? formatDate(revision.value.date) : ''}`
  if (k === 'batch_edit') return batchTitle(batchView.value.rows)
  const base = k === 'amendment' ? '修改提案' : k === 'salary' ? '薪資草稿' : lineTitle(finance.value)
  return `${base} · ${on}`
})

// ---- 項目 ----

// 投資交易的標的清單：只有含交易的草稿才讀（新標的判斷，供修改時驗證）；讀取失敗時視為都沒有
const instruments = ref<{ symbol: string; market: string }[] | null>(null)
let instrumentsRequested = false
function hasTrades(e: EventDoc): boolean {
  const f = e.payload?.finance
  return (f?.trades?.length ?? 0) > 0 || ((f?.amendments ?? []) as Amendment[]).some((a) => a.target === 'investment_trade')
}
watch(ev, (e) => {
  if (instrumentsRequested || !e || e.status !== 'draft' || !hasTrades(e)) return
  instrumentsRequested = true
  api<{ items: { symbol: string; market: string }[] }>('GET', '/v1/instruments')
    .then((r) => (instruments.value = r.items))
    .catch(() => {})
})

// 卡片用到的食品：每次讀到事件都讀取（先前失敗的重讀，已讀到的不重讀）
watch(ev, (e) => {
  if (e) for (const id of cardFoodIds(e)) void loadFood(id, { retryFailed: true })
})

const ctx = computed<ItemCtx>(() => {
  const accounts = catalogList<Account>(catalog.accounts)
  return catalogCtx(
    {
      expenseCats: catalogList(catalog.expense),
      incomeCats: catalogList(catalog.income),
      budgetCats: catalogList(catalog.budget),
      tagCats: catalogList(catalog.tag),
      accounts,
    },
    {
      status: ev.value?.status ?? 'draft',
      occurredOn: ev.value?.occurred_on ?? '',
      isKnownInstrument: knownInstrument(Array.isArray(accounts) ? accounts : [], instruments.value),
    },
  )
})
const items = computed<CardItem[]>(() => (ev.value ? cardItems(ev.value, ctx.value) : []))
// 快照修正的組成由表頭第二行的淨值代替
const compositionText = computed(() => (ev.value && !isRevision.value ? composition(items.value, ev.value, ctx.value) : ''))
const footer = computed(() => (ev.value ? cardFooter(ev.value, ctx.value) : null))

// 展開狀態以項目的 key 記在畫面上，不保存；項目組成改變（移除、取代）時清空，不讓遞補的項目展開
const expanded = ref<Record<string, boolean>>({})
watch(
  () => items.value.map((x) => `${x.key}/${x.kind}`).join(','),
  () => (expanded.value = {}),
)
function toggleExpand(key: string) {
  expanded.value = { ...expanded.value, [key]: !expanded.value[key] }
}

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
    // 修改過的食品內容已不同：清除快取，之後的卡片讀到新內容
    forgetFoods(foodIds)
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

// 新食品「加入食品資料庫」的勾選即時寫回整份草稿；有明細的紀錄去掉讀取時才有的紀錄營養與來源
function setNewFoodSave(index: number, save: boolean) {
  const cur = ev.value
  const diet = cur?.payload?.diet
  if (!cur || !diet) return
  void putPayload({
    ...cur.payload,
    diet: {
      ...diet,
      entries: (diet.entries ?? []).map(draftEntryInput),
      new_foods: (diet.new_foods ?? []).map((f, j) => (j === index ? { ...f, save } : f)),
    },
  })
}

// 批次修改的勾選即時寫回：成功後重新讀取；失敗時內容不變（勾選維持原狀），訊息顯示在卡片內
async function putBatch(input: object) {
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
      payload: { ...cur.payload, finance: input },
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
const batchApplicable = computed(() => batchView.value.rows.filter((r) => r.applicable))
const batchAllOn = computed(() => batchApplicable.value.length > 0 && batchApplicable.value.every((r) => r.selected))
const batchSomeOn = computed(() => !batchAllOn.value && batchApplicable.value.some((r) => r.selected))
function toggleBatchRow(index: number) {
  const row = batchView.value.rows[index]
  if (row) void putBatch(toggle(batchView.value, row.line_id))
}
function toggleBatchAll(e: Event) {
  const el = e.target as HTMLInputElement
  // 勾選框跟著資料變：先還原，寫回成功重新讀取後才更新
  el.checked = batchAllOn.value
  el.indeterminate = batchSomeOn.value
  void putBatch(setAll(batchView.value, !batchAllOn.value))
}

async function mealSaved() {
  editing.value = false
  await load()
  await refreshDraftSummary()
  emit('changed', { id: props.eventId, status: ev.value?.status ?? 'draft' })
}

// 開啟整份修改（記帳明細、飲食紀錄）並選到第 index 項
function openEdit(index = 0) {
  editError.value = null
  editIndex.value = index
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
}

function saveOp(op: SettingsOp) {
  void putSettings(replaceOp(settings.value.ops, opIndex.value, op), false)
}
function removeCurrentOp() {
  void putSettings(removeOp(settings.value.ops, opIndex.value), true)
}

// 修改提案逐項修改（財務與飲食共用一個面板）：項目只送輸入欄位（current、preview、before 是讀取時附上的顯示資料）
const isMealAmend = computed(() => ev.value?.kind === 'meal_amendment')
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
const amendSummary = computed(() => {
  const item = items.value[amendIndex.value]
  return item?.row.struck ? [item.row.main, item.row.amount?.text].filter(Boolean).join(' ') : undefined
})

function openAmend(i: number) {
  if (busy.value) return
  amendPanel.openAt(i)
}
const TARGET_LABEL: Record<string, string> = {
  expense_line: '支出',
  income_line: '收入',
  budget_entry: '預算異動',
  transfer: '轉移',
  balance_snapshot: '餘額',
  investment_trade: '投資交易',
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
// 修改提案的項目面板有可做的事：有其他項可留下（能移除），或這一項本身可編輯（未作廢；飲食要有預覽）
function amendPanelUseful(i: number): boolean {
  if (isMealAmend.value) {
    const a = mealAmendItems.value[i]
    return mealAmendItems.value.length > 1 || (!!a && !a.void && !!a.preview)
  }
  return amendItems.value.length > 1 || amendItems.value[i]?.action !== 'void'
}

// 展開列的「修改這一項」：開啟該種類現有的編輯器（修改彈窗完成後改為開在該項）；
// 新食品目前沒有編輯器，不提供
function editorFor(item: CardItem): (() => void) | null {
  const e = ev.value
  const i = item.sheetIndex
  if (!e || !item.editable || i === undefined) return null
  switch (e.kind) {
    case 'general':
    case 'salary':
      return canEdit.value ? () => openEdit(i) : null
    case 'meal':
      return item.kind === 'meal_entry' ? () => openEdit(i) : null
    case 'amendment':
    case 'meal_amendment':
      return amendPanelUseful(i) ? () => openAmend(i) : null
    case 'settings_change':
      return canEditOps.value ? () => openOp(i) : null
    default:
      return null
  }
}
const editors = computed(() => items.value.map(editorFor))

// 列上的勾選：新食品位置在 key（new_foods:i）
function onCheck(item: CardItem, value: boolean) {
  const index = Number(item.key.split(':')[1])
  if (item.kind === 'new_food' && Number.isInteger(index)) setNewFoodSave(index, value)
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

const rowBusy = computed(() => busy.value || saving.value)
const isDraft = computed(() => ev.value?.status === 'draft')
// 批次修改列：點列切換勾選（不展開）；已套用、已捨棄只顯示勾選結果
const batchToggle = computed(() => isBatch.value && isDraft.value)
const batchAllDisabled = computed(() => rowBusy.value || batchApplicable.value.length === 0)
</script>

<template>
  <Card outlined as="article" class="draft" data-testid="draft-slot">
    <p v-if="!ev" class="muted">{{ failed ? '無法讀取事件' : '讀取中…' }}</p>
    <template v-else>
      <header class="head">
        <span class="title">{{ headTitle }}</span>
        <span class="pill" :class="ev.status">{{ statusText[ev.status] ?? ev.status }}</span>
      </header>
      <p v-if="revision" class="sub" data-testid="net-worth">
        月底淨值 {{ formatMoney(revision.before.net_worth) }} → {{ formatMoney(revision.after.net_worth) }}（{{ formatMoney(revision.change, { sign: true }) }}）
      </p>
      <p v-if="compositionText" class="composition">{{ compositionText }}</p>
      <p v-if="ev.note" class="note">{{ ev.note }}</p>

      <label v-if="batchToggle" class="all" data-testid="batch-all">
        <input type="checkbox" :checked="batchAllOn" :indeterminate="batchSomeOn" :disabled="batchAllDisabled" @change="toggleBatchAll" />
        <span>全選</span>
      </label>
      <ul v-if="items.length" class="rows" :class="{ scroll: isBatch }" :data-testid="isBatch ? 'batch-list' : undefined">
        <ItemRow
          v-for="(item, i) in items"
          :key="item.key"
          :data-testid="isBatch ? 'batch-row' : 'item-row'"
          :item="item"
          :expanded="!!expanded[item.key]"
          :can-edit="!!editors[i]"
          :toggle-only="isBatch"
          :disabled="rowBusy || (isBatch && !isDraft)"
          @toggle="isBatch ? batchToggle && toggleBatchRow(i) : toggleExpand(item.key)"
          @edit="editors[i]?.()"
          @check="onCheck(item, $event)"
        />
      </ul>

      <div v-if="footer" class="footer" data-testid="card-footer">
        <p v-for="(l, i) in footer.lines" :key="i" class="sum" :class="{ ok: l.ok, bad: l.bad }">
          <Icon v-if="l.ok" name="check" size="sm" />
          <span>{{ l.text }}</span>
        </p>
      </div>

      <p v-if="actionError" class="err" role="alert">{{ actionError }}</p>
      <div v-if="isDraft" class="actions">
        <Button :disabled="busy || saving" @click="act('confirm')">{{ isRevision ? '確認更新' : isSettings || isBatch ? '確認套用' : '確認入帳' }}</Button>
        <Button v-if="canEdit || (ev.kind === 'meal' && canEditMeal)" variant="secondary" :disabled="busy" @click="openEdit(0)">修改</Button>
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
        :summary="amendSummary"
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
          :start="editIndex"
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
.sub,
.composition {
  margin-top: 4px;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.note {
  margin-top: 4px;
  font-size: var(--fs-body-sm);
  color: var(--text-muted);
  overflow-wrap: anywhere;
}
.rows {
  list-style: none;
  padding: 0;
  margin: 10px 0 0;
  border-top: 1px solid var(--border);
}
/* 批次修改的長清單以固定高度捲動；畫面外的列略過排版與繪製，1,000 列仍順暢 */
.scroll {
  max-height: 360px;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.scroll > :deep(.item) {
  content-visibility: auto;
  contain-intrinsic-size: auto 48px;
}
.all {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 10px;
}
.footer {
  margin-top: 4px;
  padding-top: 8px;
  border-top: 1px solid var(--border);
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.sum {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0;
  font-size: var(--fs-body-sm);
  font-weight: 600;
}
.sum.ok {
  color: var(--accent-strong);
}
.sum.bad {
  color: var(--danger);
}
.err {
  margin-top: 10px;
  color: var(--danger);
  font-size: var(--fs-md);
}
.muted {
  color: var(--text-muted);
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
