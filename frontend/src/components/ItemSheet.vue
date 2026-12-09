<script setup lang="ts">
import { computed, KeepAlive, nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import type { Amendment } from '../lib/amendmentEdit'
import { api, ApiError } from '../lib/api'
import type { DietAmendment, EventDoc } from '../lib/events'
import { loadInstruments } from '../lib/instrumentCache'
import { amendRow, financeAmendView, mealAmendView } from '../lib/items/amend'
import { adapterFor, EVENT_KIND_NAME, hasTrades, templateAdapter, templateDeduction, type CardItem, type SheetEntry } from '../lib/items/events'
import { itemDef } from '../lib/items/registry'
import {
  addEntry,
  applyServerError,
  DATE_ID,
  dirtyCount,
  initSheet,
  isDirty,
  normalizeUntouched,
  removeCurrent,
  selectEntry,
  validateAll,
  visibleEntries,
  type SheetState,
} from '../lib/items/sheet'
import {
  deductAccount,
  deductionDirty,
  hiddenDeduction,
  setDeductAccount,
  settleDeduction,
  templateDirtyCount,
} from '../lib/items/template'
import type { ItemKind } from '../lib/items/types'
import { useItemCtx } from '../lib/items/useItemCtx'
import { useSheetCatalog } from '../lib/items/useSheetCatalog'
import { useSheetForm } from '../lib/items/useSheetForm'
import { showError } from '../lib/notice'
import Button from './Button.vue'
import DeductAccountField from './DeductAccountField.vue'
import Icon from './Icon.vue'
import ItemField from './ItemField.vue'
import ItemRow from './ItemRow.vue'
import Sheet from './Sheet.vue'

// 修改彈窗：以項目切換、修改、新增、移除，一次儲存整份草稿。
// 狀態與規則在 lib/items/sheet（純函式），目錄需求與表單接線在 useSheetCatalog、useSheetForm，
// 這裡只負責畫面、事件與送出
const props = defineProps<{
  modelValue: boolean
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  event: EventDoc<any>
  start: number
  // 週期性範本：沒有日期欄；deduction 時唯一一筆支出可設定扣款帳戶（扣款餘額不列為項目）。
  // 以 save 寫回範本（取代以事件 PUT 寫回草稿），失敗時丟出 ApiError 由彈窗歸到欄位
  template?: { deduction: boolean; save: (payload: Record<string, unknown>) => Promise<unknown> }
}>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; saved: []; stale: [] }>()

const title = computed(() => (props.template ? '修改內容' : `修改 · ${EVENT_KIND_NAME[props.event.kind] ?? '草稿'}`))

const adapter = computed(() => (props.template ? templateAdapter(props.template.deduction) : adapterFor(props.event)))
const ctx = useItemCtx(() => props.event)
const state = shallowRef<SheetState | null>(null)
const saving = ref(false)
const confirmingClose = ref(false)
const plusOpen = ref(false)

// 範本的扣款（條件成立時）：扣款餘額不列在項目列，由支出表單下方的扣款帳戶欄位編輯
const deduction = computed(() => (props.template?.deduction && state.value ? templateDeduction(state.value.entries) : null))
const hidden = computed(() => (props.template?.deduction && state.value ? hiddenDeduction(state.value) : null))
const visible = computed(() => (state.value ? visibleEntries(state.value).filter((e) => e.id !== hidden.value) : []))
const current = computed(() => visible.value.find((e) => e.id === state.value?.current) ?? null)

const { catalogError, retryCatalog, budgetCurrencyOf } = useSheetCatalog(() => props.event)
const sheetForm = useSheetForm({ event: () => props.event, state, visible, ctx, saving, budgetCurrencyOf })
const { isChange, amendmentOf, formOf, errorsOf, formProps, formListeners, extras } = sheetForm

// 開啟時的 payload；卡片重新讀取後內容不同（例如 AI 取代了草稿）就關閉，不以舊的項目寫回
let snapshot = ''
const payloadJson = () => JSON.stringify(props.event.payload ?? null)

function init() {
  const a = adapter.value
  if (!a) return
  snapshot = payloadJson()
  const s = initSheet(a, props.event, props.start, ctx.value)
  sheetForm.reset(s.entries)
  state.value = null
  state.value = s
  saving.value = false
  confirmingClose.value = false
  plusOpen.value = false
  // 標的清單（新標的判斷）：先前讀取失敗的在這裡重讀
  if (hasTrades(props.event)) void loadInstruments()
}

// 範本的扣款：新增、移除或修改項目使條件改變時，扣款餘額在一般項目與扣款欄位之間轉換。
// 同步執行，以每次指派的前後狀態比較；開啟時先清空，不與上次開啟的狀態比較
watch(
  state,
  (next, prev) => {
    if (!props.template?.deduction || !next || !prev) return
    const settled = settleDeduction(prev, next)
    if (settled !== next) state.value = settled
  },
  { flush: 'sync' },
)

// 目錄較晚載入（例如帳戶清單）：還沒修改的項目依目錄正規化，不因此出現未儲存
watch(ctx, (c) => {
  if (state.value) state.value = normalizeUntouched(state.value, c)
})

function close() {
  confirmingClose.value = false
  emit('update:modelValue', false)
}

watch(
  () => [payloadJson(), props.event.status] as const,
  ([json, status]) => {
    if (props.modelValue && (json !== snapshot || status !== 'draft')) close()
  },
)

// ---- 項目 ----

const changes = computed(() => {
  const s = state.value
  if (!s) return 0
  return props.template?.deduction ? templateDirtyCount(s, ctx.value) : dirtyCount(s, ctx.value)
})
const dateChanged = computed(() => !!state.value && state.value.date !== null && state.value.date !== props.event.occurred_on)
// 放棄詢問的項數：項目的修改加上事件日期的修改
const unsaved = computed(() => changes.value + (dateChanged.value ? 1 : 0))

function kindLabel(e: SheetEntry): string {
  const label = itemDef(e.kind).label
  return isChange(e) ? `${e.void ? '作廢' : '修改'}${label}` : label
}
function mainText(e: SheetEntry): string {
  const def = itemDef(e.kind)
  const view = def.view ?? ((x: unknown) => x)
  if (e.value !== null) return def.row(view(e.value), ctx.value).main || '（未填）'
  if (e.target) return def.row(e.target, ctx.value).main || '（未填）'
  return '找不到原紀錄'
}

const strip = computed(() =>
  visible.value.map((e, i) => ({
    id: e.id,
    n: i + 1,
    kind: kindLabel(e),
    main: mainText(e),
    dirty: isDirty(e, itemDef(e.kind), ctx.value) || (e.id === deduction.value?.expense.id && deductionDirty(state.value!, ctx.value)),
    error: !!state.value?.errors.has(e.id),
  })),
)

// 目前項目切換時捲入可視範圍。各項目的表單保留在 KeepAlive 中：輸入到一半的內容（例如明細列）
// 與它回報的未完成狀態跟著保留，切回時仍看得到
const stripEl = ref<HTMLElement | null>(null)
watch(
  () => state.value?.current,
  async (id) => {
    if (id === undefined) return
    await nextTick()
    stripEl.value?.querySelector<HTMLElement>(`[data-id="${id}"]`)?.scrollIntoView?.({ inline: 'nearest', block: 'nearest' })
  },
)

function select(id: number) {
  if (saving.value || !state.value) return
  plusOpen.value = false
  state.value = selectEntry(state.value, id)
}

// 「+」：只有一種可新增時直接新增，多種時展開選單；選單開著時按 Esc 或點選單外面關閉
const plusKinds = computed<ItemKind[] | null>(() => adapter.value?.sheetKinds ?? null)
const plusEl = ref<HTMLElement | null>(null)
const plusMenuEl = ref<HTMLElement | null>(null)
function onPlus() {
  const kinds = plusKinds.value
  if (saving.value || !kinds) return
  if (kinds.length === 1) add(kinds[0])
  else plusOpen.value = !plusOpen.value
}
function add(kind: ItemKind) {
  if (!state.value || saving.value) return
  plusOpen.value = false
  state.value = addEntry(state.value, kind, ctx.value)
}
function onOutside(e: Event) {
  const t = e.target as Node | null
  if (t && (plusEl.value?.contains(t) || plusMenuEl.value?.contains(t))) return
  plusOpen.value = false
}
// Esc 只關選單：在捕獲階段攔下，不讓彈窗把它當成關閉
function onMenuKey(e: KeyboardEvent) {
  if (e.key !== 'Escape') return
  e.stopPropagation()
  plusOpen.value = false
  plusEl.value?.focus()
}
function listenOutside(on: boolean) {
  if (on) {
    document.addEventListener('pointerdown', onOutside, true)
    document.addEventListener('keydown', onMenuKey, true)
  } else {
    document.removeEventListener('pointerdown', onOutside, true)
    document.removeEventListener('keydown', onMenuKey, true)
  }
}
watch(plusOpen, listenOutside)
onBeforeUnmount(() => listenOutside(false))

// 項目列只剩一項時不移除（範本的扣款餘額不算項目）；狀態有變才清掉該項回報的狀態
function remove() {
  const s = state.value
  if (!s || saving.value || visible.value.length <= 1) return
  const next = removeCurrent(s)
  if (next === s) return
  state.value = next
  sheetForm.forget(s.current)
}

// ---- 扣款帳戶（範本）----

const showDeduct = computed(() => !!current.value && current.value.id === deduction.value?.expense.id)
const deductValue = computed(() => (state.value ? deductAccount(state.value) : null))
const accountList = computed(() => (Array.isArray(ctx.value.accounts) ? ctx.value.accounts : []))
function setDeduct(id: string | null) {
  if (!state.value || saving.value) return
  state.value = setDeductAccount(state.value, id)
}

function setDate(e: Event) {
  const s = state.value
  if (!s) return
  const errors = new Map(s.errors)
  errors.delete(DATE_ID)
  state.value = { ...s, date: (e.target as HTMLInputElement).value, errors }
}
const dateError = computed(() => state.value?.errors.get(DATE_ID)?.occurred_on)
const showDate = computed(() => !!state.value && state.value.date !== null && !props.template)

// ---- 目標紀錄（變更類項目）----

// 以修改列的呈現顯示原紀錄（含日期），不含提案的修改
const targetItem = computed<CardItem | null>(() => {
  const e = current.value
  const a = e && isChange(e) ? amendmentOf(e) : undefined
  if (!e || !a) return null
  const view = props.event.kind === 'amendment' ? financeAmendView(a as Amendment) : mealAmendView(a as DietAmendment)
  const row = amendRow({ ...view, action: 'update', set: {} }, ctx.value)
  return { key: `target:${e.id}`, kind: e.kind, row: { ...row, label: itemDef(e.kind).label }, fields: [], editable: false }
})

// ---- 表單 ----

const form = computed(() => formOf(current.value))

// 這一項的錯誤中，欄位區沒有顯示在欄位下的（項目層級 ''、或欄位區目前沒有這個欄位），顯示在表單上方。
// 欄位區以 errorKeys 公開它目前顯示的錯誤鍵；沒有表單時全部顯示在上方
const formRef = ref<{ errorKeys?: string[] } | null>(null)
const entryMessages = computed(() => {
  const e = current.value
  if (!e) return []
  const shown = new Set(form.value ? (formRef.value?.errorKeys ?? []) : [])
  if (showDeduct.value) shown.add('deduct_account')
  const list = Object.entries(errorsOf(e))
    .filter(([k]) => k === '' || !shown.has(k))
    .map(([, m]) => m)
  return [...new Set(list)]
})

// ---- 關閉與儲存 ----

// 取消、✕、背景、Esc、向下滑動：有未儲存的修改時先詢問；儲存中不可關閉
function requestClose() {
  if (saving.value) return
  if (unsaved.value > 0) confirmingClose.value = true
  else close()
}
function onSheetModel(open: boolean) {
  if (!open) requestClose()
}

const canSave = computed(() => !saving.value && (changes.value > 0 || dateChanged.value) && !catalogError.value)
const saveText = computed(() => (saving.value ? '儲存中…' : changes.value > 0 ? `儲存 ${changes.value} 項變更` : '儲存'))

async function save() {
  const a = adapter.value
  if (!state.value || !a || !canSave.value) return
  // 草稿內容已與開啟時不同：不覆蓋新內容
  if (payloadJson() !== snapshot) return close()
  const s = validateAll(state.value, ctx.value, extras(), hidden.value)
  state.value = s
  if (s.errors.size > 0) return
  const out = a.payload(props.event, s.entries, s.date)
  saving.value = true
  try {
    if (props.template) await props.template.save(out.payload)
    else
      await api('PUT', `/v1/events/${props.event.id}`, {
        kind: props.event.kind,
        occurred_on: out.occurred_on,
        note: props.event.note,
        source: props.event.source,
        payload: out.payload,
      })
    saving.value = false
    close()
    emit('saved')
  } catch (e) {
    // 範本沒有草稿狀態：conflict 與其他錯誤一樣歸到欄位或頁尾
    if (e instanceof ApiError && e.code === 'conflict' && !props.template) await onConflict(e)
    else if (e instanceof ApiError) state.value = applyServerError(state.value!, a, e.field ?? '', e.message)
    else showError(e)
  } finally {
    saving.value = false
  }
}

// conflict：重新讀取；已不是草稿（他處確認或捨棄）就顯示訊息並關閉，否則訊息留在彈窗、保留修改
async function onConflict(e: ApiError) {
  let status = 'draft'
  try {
    status = (await api<{ status: string }>('GET', `/v1/events/${props.event.id}`)).status
  } catch {
    // 讀不到時當作仍是草稿，訊息留在彈窗
  }
  if (status !== 'draft') {
    saving.value = false
    showError(e)
    close()
    emit('stale')
  } else if (state.value) {
    state.value = { ...state.value, general: e.message }
  }
}

// 每次開啟都依目前的事件重新建立狀態（放在最後：init 用到上面定義的函式）
watch(
  () => props.modelValue,
  (open) => {
    if (open) init()
  },
  { immediate: true },
)
</script>

<template>
  <Sheet v-if="adapter" :model-value="modelValue" :title="title" full @update:model-value="onSheetModel">
    <template #header>
      <ItemField v-if="showDate" class="date" label="日期" :error="dateError">
        <input
          type="date"
          name="occurred_on"
          :value="state!.date"
          :disabled="saving"
          :aria-invalid="!!dateError"
          @input="setDate"
        />
      </ItemField>
      <div class="strip-row">
        <div ref="stripEl" class="strip" role="tablist" aria-label="項目">
          <button
            v-for="t in strip"
            :key="t.id"
            type="button"
            role="tab"
            class="tab"
            :class="{ on: t.id === state?.current }"
            :data-id="t.id"
            :aria-selected="t.id === state?.current"
            :aria-label="`第 ${t.n} 項 ${t.kind} ${t.main}`"
            :disabled="saving"
            @click="select(t.id)"
          >
            <span class="tab-kind">{{ t.n }}. {{ t.kind }}</span>
            <span class="tab-main">{{ t.main }}</span>
            <i v-if="t.error" class="dot error" data-testid="dot-error" />
            <i v-else-if="t.dirty" class="dot dirty" data-testid="dot-dirty" />
          </button>
        </div>
        <button
          v-if="plusKinds"
          ref="plusEl"
          type="button"
          class="plus"
          aria-label="新增項目"
          :aria-expanded="plusKinds.length > 1 ? plusOpen : undefined"
          :disabled="saving"
          @click="onPlus"
        >
          <Icon name="plus" />
        </button>
      </div>
      <div v-if="plusOpen && plusKinds" ref="plusMenuEl" class="plus-menu" role="menu" aria-label="新增項目">
        <button v-for="k in plusKinds" :key="k" type="button" role="menuitem" :disabled="saving" @click="add(k)">
          {{ itemDef(k).label }}
        </button>
      </div>
    </template>

    <form v-if="current" class="entry" novalidate @submit.prevent="save">
      <p v-for="(m, i) in entryMessages" :key="i" class="err top" role="alert">{{ m }}</p>
      <template v-if="targetItem">
        <p class="hint">原紀錄</p>
        <p v-if="current.void" class="void-box" role="note">這一項會作廢這筆紀錄</p>
        <ul class="target">
          <ItemRow :item="targetItem" :expanded="false" :can-edit="false" />
        </ul>
      </template>
      <KeepAlive>
        <component
          :is="form"
          v-if="form"
          :key="current.id"
          ref="formRef"
          :model-value="current.value"
          v-bind="formProps(current)"
          v-on="formListeners(current)"
        />
      </KeepAlive>
      <DeductAccountField
        v-if="showDeduct"
        :model-value="deductValue"
        :accounts="accountList"
        :currency="current.value.currency ?? 'TWD'"
        :amount="current.value.amount ?? ''"
        :balances="null"
        :disabled="saving"
        :error="errorsOf(current).deduct_account"
        @update:model-value="setDeduct"
      />
    </form>

    <template #footer>
      <p v-if="state?.general" class="err general" role="alert">{{ state.general }}</p>
      <p v-if="catalogError" class="err general" role="alert">
        {{ catalogError }}
        <button type="button" class="retry" @click="retryCatalog">重試</button>
      </p>
      <div v-if="confirmingClose" class="actions" role="alertdialog" :aria-label="`放棄 ${unsaved} 項未儲存的修改？`">
        <span class="ask">放棄 {{ unsaved }} 項未儲存的修改？</span>
        <Button variant="secondary" @click="confirmingClose = false">繼續修改</Button>
        <Button variant="danger" @click="close">放棄</Button>
      </div>
      <div v-else class="actions">
        <Button class="remove" variant="danger" :disabled="saving || visible.length <= 1" @click="remove">移除這一項</Button>
        <Button variant="secondary" :disabled="saving" @click="requestClose">取消</Button>
        <Button :disabled="!canSave" :aria-busy="saving" @click="save">{{ saveText }}</Button>
      </div>
    </template>
  </Sheet>
</template>

<style scoped>
.date {
  margin-bottom: 8px;
}
.date input {
  min-height: var(--tap);
  padding: 0 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  background: var(--bg);
  color: var(--text);
  font: inherit;
}
/* 項目列：橫向捲動；「+」固定在右側，不隨捲動 */
.strip-row {
  display: flex;
  align-items: center;
  gap: 6px;
}
.strip {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  gap: 6px;
  overflow-x: auto;
  padding: 8px 2px 10px;
  scroll-snap-type: x proximity;
}
.tab {
  position: relative;
  flex: none;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  max-width: 170px;
  padding: 6px 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius-control);
  background: var(--bg);
  color: var(--text);
  font: inherit;
  font-size: var(--fs-sm);
  text-align: left;
  scroll-snap-align: start;
  cursor: pointer;
}
.tab.on {
  border-color: var(--accent);
  background: var(--accent-soft);
  color: var(--accent-strong);
  font-weight: 600;
}
.tab-kind,
.tab-main {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.dot {
  position: absolute;
  top: -4px;
  right: -4px;
  width: 10px;
  height: 10px;
  border-radius: 50%;
  border: 2px solid var(--bg);
}
.dot.dirty {
  background: var(--warn-text);
}
.dot.error {
  background: var(--danger);
}
.plus {
  flex: none;
  width: var(--tap);
  height: var(--tap);
  display: flex;
  align-items: center;
  justify-content: center;
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius-control);
  background: var(--bg);
  color: var(--accent-strong);
  cursor: pointer;
}
.plus-menu {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px;
  padding-bottom: 10px;
}
.plus-menu button {
  min-height: var(--tap);
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-control);
  background: var(--bg);
  color: var(--text);
  font: inherit;
  font-weight: 600;
}
.entry {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.hint {
  margin: 0;
  font-size: var(--fs-sm);
  color: var(--text-muted);
}
.target {
  list-style: none;
  margin: 0;
  padding: 0 10px;
  border-radius: var(--radius-control);
  background: var(--bg-subtle);
}
.void-box {
  margin: 0;
  padding: 10px 12px;
  border-radius: var(--radius-control);
  background: var(--warn-bg);
  color: var(--warn-text);
}
.err {
  margin: 0;
  color: var(--danger);
  font-size: var(--fs-md);
}
.general {
  margin-bottom: 8px;
}
.retry {
  margin-left: 8px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  cursor: pointer;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
}
.remove,
.ask {
  margin-right: auto;
}
</style>
