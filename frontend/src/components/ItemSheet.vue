<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, watch, watchPostEffect } from 'vue'
import { AMEND_LOCKED, type AmendTarget, type Amendment } from '../lib/amendmentEdit'
import { api, ApiError } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import type { DietAmendment, DietEntry, DietNewFood, EventDoc } from '../lib/events'
import { loadInstruments } from '../lib/instrumentCache'
import { amendRow, financeAmendView, mealAmendView } from '../lib/items/amend'
import { adapterFor, type CardItem, type SheetEntry } from '../lib/items/events'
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
  updateEntry,
  validateAll,
  visibleEntries,
  type SheetState,
} from '../lib/items/sheet'
import type { ItemKind } from '../lib/items/types'
import { useItemCtx } from '../lib/items/useItemCtx'
import { mealFormValue, newFoodOptions } from '../lib/mealForm'
import { showError } from '../lib/notice'
import Button from './Button.vue'
import Icon from './Icon.vue'
import ItemField from './ItemField.vue'
import ItemRow from './ItemRow.vue'
import Sheet from './Sheet.vue'

// 修改彈窗：以項目切換、修改、新增、移除，一次儲存整份草稿。
// 狀態與規則在 lib/items/sheet（純函式），這裡只負責畫面、事件與送出
const props = defineProps<{
  modelValue: boolean
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  event: EventDoc<any>
  start: number
  // 週期性範本：沒有日期欄
  template?: { deduction: boolean }
}>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; saved: []; stale: [] }>()

const KIND_TITLE: Record<string, string> = {
  general: '記帳',
  salary: '薪資',
  meal: '飲食',
  amendment: '修改提案',
  meal_amendment: '飲食修改提案',
  settings_change: '設定變更',
}
const title = computed(() => `修改 · ${KIND_TITLE[props.event.kind] ?? '草稿'}`)

const adapter = computed(() => adapterFor(props.event))
const ctx = useItemCtx(() => props.event)
const state = shallowRef<SheetState | null>(null)
const saving = ref(false)
const confirmingClose = ref(false)
const plusOpen = ref(false)
// 欄位區自己回報、不在值裡的狀態（以項目 id 為鍵）：明細有誤（MealFields 的 invalid）、食材讀取中或失敗（blocked）
const invalid = ref<Record<number, boolean>>({})
const blocked = ref<Record<number, boolean>>({})
// 變更類項目的比較基準（開啟時算一次，欄位區以物件身分判斷外部換值，不每次重算）
let originals = new Map<number, unknown>()

// 開啟時的 payload；卡片重新讀取後內容不同（例如 AI 取代了草稿）就關閉，不以舊的項目寫回
let snapshot = ''
const payloadJson = () => JSON.stringify(props.event.payload ?? null)

// eslint-disable-next-line @typescript-eslint/no-explicit-any
function hasTrades(ev: EventDoc<any>): boolean {
  const f = ev.payload?.finance
  return (f?.trades?.length ?? 0) > 0 || ((f?.amendments ?? []) as Amendment[]).some((a) => a.target === 'investment_trade')
}

function init() {
  const a = adapter.value
  if (!a) return
  snapshot = payloadJson()
  const s = initSheet(a, props.event, props.start, ctx.value)
  originals = new Map(s.entries.map((e) => [e.id, originalOf(e)]))
  state.value = s
  saving.value = false
  confirmingClose.value = false
  plusOpen.value = false
  invalid.value = {}
  blocked.value = {}
  // 標的清單（新標的判斷）：先前讀取失敗的在這裡重讀
  if (hasTrades(props.event)) void loadInstruments()
}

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

const visible = computed(() => (state.value ? visibleEntries(state.value) : []))
const current = computed(() => visible.value.find((e) => e.id === state.value?.current) ?? null)
const changes = computed(() => (state.value ? dirtyCount(state.value, ctx.value) : 0))
const dateChanged = computed(() => !!state.value && state.value.date !== null && state.value.date !== props.event.occurred_on)
// 放棄詢問的項數：項目的修改加上事件日期的修改
const unsaved = computed(() => changes.value + (dateChanged.value ? 1 : 0))

const isChange = (e: SheetEntry) => e.source?.group === 'amendments'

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
    dirty: isDirty(e, itemDef(e.kind), ctx.value),
    error: !!state.value?.errors.has(e.id),
  })),
)

// 目前項目切換時捲入可視範圍；表單重新掛載，前一個表單的明細錯誤狀態不再適用
const stripEl = ref<HTMLElement | null>(null)
watch(
  () => state.value?.current,
  async (id) => {
    if (id === undefined) return
    if (invalid.value[id]) invalid.value = { ...invalid.value, [id]: false }
    await nextTick()
    stripEl.value?.querySelector<HTMLElement>(`[data-id="${id}"]`)?.scrollIntoView?.({ inline: 'nearest', block: 'nearest' })
  },
)

function select(id: number) {
  if (saving.value || !state.value) return
  plusOpen.value = false
  state.value = selectEntry(state.value, id)
}

// 「+」：只有一種可新增時直接新增，多種時展開選單
const plusKinds = computed<ItemKind[] | null>(() => adapter.value?.sheetKinds ?? null)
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

function remove() {
  if (!state.value || saving.value) return
  state.value = removeCurrent(state.value)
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

// eslint-disable-next-line @typescript-eslint/no-explicit-any
const payload = computed<any>(() => props.event.payload ?? {})
function amendmentOf(e: SheetEntry): Amendment | DietAmendment | undefined {
  if (!e.source) return undefined
  return props.event.kind === 'amendment'
    ? payload.value.finance?.amendments?.[e.source.index]
    : payload.value.diet?.amendments?.[e.source.index]
}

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

function originalOf(e: SheetEntry): unknown {
  if (!isChange(e) || !e.target) return undefined
  return e.kind === 'meal_entry' ? mealFormValue(e.target as unknown as DietEntry) : e.target
}

const catalog = useCatalog()
function budgetCurrencyOf(id: unknown): string | undefined {
  const b = (catalog.budget.data.value ?? []).find((x) => x.id === id)
  return b ? (b.currency ?? 'TWD') : undefined
}

// 同一張草稿的新食品（品名欄可 @ 引用）：彈窗中目前的新食品內容
const newFoods = computed(() =>
  newFoodOptions(visible.value.filter((e) => e.kind === 'new_food').map((e) => e.value as DietNewFood)),
)

const form = computed(() => {
  const e = current.value
  return e && e.value !== null && !e.void ? (itemDef(e.kind).form ?? null) : null
})

const errorsOf = (e: SheetEntry) => state.value?.errors.get(e.id) ?? {}

// 依種類給欄位區的 props：變更類項目有原值與鎖定欄位，收入修改提案不依帳戶改幣別，
// 預算異動修改只列同幣別預算，草稿的投資交易判斷新標的，飲食草稿可引用新食品
function formProps(e: SheetEntry): Record<string, unknown> {
  const p: Record<string, unknown> = { errors: errorsOf(e), disabled: saving.value }
  const change = isChange(e)
  if (change) p.original = originals.get(e.id)
  if (change && props.event.kind === 'amendment') {
    const target = (amendmentOf(e) as Amendment | undefined)?.target as AmendTarget | undefined
    p.locked = target ? AMEND_LOCKED[target] : []
  }
  if (e.kind === 'income' && change) p.keepCurrency = true
  if (e.kind === 'trade' && !change) p.isKnown = ctx.value.isKnownInstrument
  if (e.kind === 'budget_entry' && change) p.onlyCurrency = budgetCurrencyOf(e.target?.budget_id)
  if (e.kind === 'meal_entry' && !change && props.event.kind === 'meal') p.newFoods = newFoods.value
  return p
}

// 只接該種類欄位區會送出的事件，其餘不掛（避免落到根元素成為原生事件監聽）
function formListeners(e: SheetEntry): Record<string, (v: boolean) => void> {
  if (e.kind === 'meal_entry') return { invalid: (v) => (invalid.value = { ...invalid.value, [e.id]: v }) }
  if (e.kind.startsWith('op:')) return { blocked: (v) => (blocked.value = { ...blocked.value, [e.id]: v }) }
  return {}
}

function onUpdate(id: number, value: unknown) {
  if (!state.value || saving.value) return
  state.value = updateEntry(state.value, id, value)
}

// 這一項的錯誤中，表單沒有顯示在欄位下的（項目層級、或沒有對應欄位的鍵），顯示在表單上方
const formEl = ref<HTMLElement | null>(null)
const entryMessages = shallowRef<string[]>([])
watchPostEffect(() => {
  const e = current.value
  const errors = e ? errorsOf(e) : {}
  const shown = new Set(
    [...(formEl.value?.querySelectorAll('.err') ?? [])].filter((el) => !el.classList.contains('top')).map((el) => el.textContent?.trim()),
  )
  const list = Object.entries(errors)
    .filter(([k, m]) => k === '' || !shown.has(m))
    .map(([, m]) => m)
  const next = [...new Set(list)]
  if (next.join('\n') !== entryMessages.value.join('\n')) entryMessages.value = next
})

// ---- 目錄 ----

type CatKey = 'expense' | 'income' | 'budget' | 'tag' | 'accounts'
const FINANCE_LISTS: CatKey[] = ['expense', 'income', 'budget', 'tag', 'accounts']
const CATEGORY_OPS = ['category_create', 'category_merge', 'category_archive', 'budget_rule_create']
// 這張草稿的表單需要的目錄；讀取失敗時上方顯示錯誤與重試，並停用儲存
const neededLists = computed<CatKey[]>(() => {
  switch (props.event.kind) {
    case 'general':
    case 'salary':
    case 'amendment':
      return FINANCE_LISTS
    case 'settings_change':
      return ((payload.value.settings?.ops ?? []) as { op: string }[]).some((o) => CATEGORY_OPS.includes(o.op))
        ? ['expense', 'income', 'budget', 'tag']
        : []
    default:
      return []
  }
})
const failedLists = computed(() => neededLists.value.map((k) => catalog[k]).filter((r) => r.error.value))
const catalogError = computed(() => failedLists.value[0]?.error.value?.message ?? '')
function retryCatalog() {
  for (const r of failedLists.value) void r.reload()
}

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

function extras(): Map<number, Record<string, string>> {
  const m = new Map<number, Record<string, string>>()
  for (const [id, v] of Object.entries(invalid.value)) if (v) m.set(Number(id), { '': '明細尚未完成，請先修正' })
  for (const [id, v] of Object.entries(blocked.value)) if (v) m.set(Number(id), { '': '食材尚未讀取完成，暫時無法儲存' })
  return m
}

async function save() {
  const a = adapter.value
  if (!state.value || !a || !canSave.value) return
  // 草稿內容已與開啟時不同：不覆蓋新內容
  if (payloadJson() !== snapshot) return close()
  const s = validateAll(state.value, ctx.value, extras())
  state.value = s
  if (s.errors.size > 0) return
  const out = a.payload(props.event, s.entries, s.date)
  saving.value = true
  try {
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
    if (e instanceof ApiError && e.code === 'conflict') await onConflict(e)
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
      <div v-if="plusOpen && plusKinds" class="plus-menu" role="menu" aria-label="新增項目">
        <button v-for="k in plusKinds" :key="k" type="button" role="menuitem" :disabled="saving" @click="add(k)">
          {{ itemDef(k).label }}
        </button>
      </div>
    </template>

    <form v-if="current" :key="current.id" ref="formEl" class="entry" novalidate @submit.prevent="save">
      <p v-for="(m, i) in entryMessages" :key="i" class="err top" role="alert">{{ m }}</p>
      <template v-if="targetItem">
        <p class="hint">原紀錄</p>
        <p v-if="current.void" class="void-box" role="note">這一項會作廢這筆紀錄</p>
        <ul class="target">
          <ItemRow :item="targetItem" :expanded="false" :can-edit="false" />
        </ul>
      </template>
      <component
        :is="form"
        v-if="form"
        :model-value="current.value"
        v-bind="formProps(current)"
        v-on="formListeners(current)"
        @update:model-value="onUpdate(current.id, $event)"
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
