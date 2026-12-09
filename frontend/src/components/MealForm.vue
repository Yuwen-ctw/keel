<script lang="ts">
import type { Food } from '../lib/diet'
import type { MealFormValue } from '../lib/mealForm'

// 新增模式送出結果不明時保留的表單內容，重開時還原；food 為引用中的食品內容（還原單位選單與營養換算）
export interface MealSnapshot {
  value: MealFormValue
  food: Food | null
}
</script>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef } from 'vue'
import { api, ApiError } from '../lib/api'
import { AmendmentAlreadyApplied, useAmendmentCommit } from '../lib/amendments'
import { toTaipeiLocal } from '../lib/dates'
import { draftEntryInput, NUTRIENTS } from '../lib/diet'
import type { DietEntry, EventDoc } from '../lib/events'
import { cachedFood, rememberFood } from '../lib/foodCache'
import { isFormError, STALE_MESSAGE, type useManualCreate } from '../lib/manualCreate'
import {
  blankMealForm,
  COMPONENTS_INVALID_MESSAGE,
  buildMealSet,
  draftEntryFromForm,
  mealFormValue,
  newEntryFromForm,
  newFoodOptions,
  validateMealForm,
} from '../lib/mealForm'
import { showError, showNotice } from '../lib/notice'
import Button from './Button.vue'
import MealFields from './fields/MealFields.vue'
import Sheet from './Sheet.vue'

// draft：修改草稿中的一筆，整份 payload 以 PUT 寫回（需 event 與 index）。
// posted：修改已入帳的紀錄，建立 meal_amendment 後立即確認。
// amendment：修改提案草稿中的一項：entry 為套用提案後的內容（初始值），current 為比較基準；
// 不呼叫任何 API，算出 set 後以 submit-set 交給上層送出。
// new：手動新增一筆已確認的紀錄，品名欄可用 @ 引用食品；送出由上層傳入的 manual 負責。
// 欄位與規則在 MealFields 與 lib/mealForm，這裡只負責外框：送出、錯誤與作廢。
const props = defineProps<{
  entry?: DietEntry
  mode: 'draft' | 'posted' | 'amendment' | 'new'
  manual?: ReturnType<typeof useManualCreate<MealSnapshot>>
  event?: EventDoc
  index?: number
  current?: DietEntry
  // 修改提案這一項原本的 set；其中的 nutrients、components: []、eaten_at 不能因為表單沒動就遺失
  originalSet?: Record<string, unknown>
  busy?: boolean
  // 已歸屬到這一項的錯誤，欄位為 set.<欄位>
  error?: { field?: string; message: string } | null
}>()
const emit = defineEmits<{ saved: []; cancel: []; 'submit-set': [set: Record<string, unknown>] }>()

// init 為表單的初始內容；base 為比較基準：修改提案時為目前內容，其餘與初始內容相同
const init: DietEntry | undefined = props.entry
const base: DietEntry | undefined = props.mode === 'amendment' && props.current ? props.current : init

// 新增模式：上一次送出結果不明時，以保留的內容初始化
const snap = props.mode === 'new' ? (props.manual?.restore.value ?? null) : null
if (snap?.food) rememberFood(snap.food)
const value = shallowRef<MealFormValue>(snap?.value ?? (init ? mealFormValue(init) : blankMealForm([])))

// 草稿中可引用同一張草稿的新食品
const newFoods = computed(() =>
  props.mode === 'draft' ? newFoodOptions(props.event?.payload?.diet?.new_foods) : undefined,
)

const isBusy = computed(() => !!props.busy || !!props.manual?.busy.value)
const saving = ref(false)
const errors = ref<Record<string, string>>({})
const componentsInvalid = ref(false)

// 錯誤欄位對應到表單欄位；引用的食品錯誤顯示在品名欄，沒有對應欄位的顯示在表單底部（鍵為空字串）
const FORM_KEYS: string[] = ['eaten_at', 'meal_tag', 'name', 'quantity', 'unit', 'note', ...NUTRIENTS.map((n) => n.key)]
function formKey(name: string): string {
  if (name === 'food_id' || name === 'food_ref') return 'name'
  return FORM_KEYS.includes(name) ? name : ''
}
// 一筆紀錄內的欄位路徑（例如 unit、nutrients.energy、components[0].unit）對應到表單欄位：
// 明細各項的錯誤一律顯示在明細區，不可落到紀錄本身同名的欄位
function pathKey(path: string): string {
  if (/^components(\[|\.|$)/.test(path)) return 'components'
  return formKey(path.split('.').pop() ?? '')
}
const propError = computed<Record<string, string>>(() => {
  const e = props.error
  if (!e) return {}
  const m = /^set\.(.+)$/.exec(e.field ?? '')
  return { [m ? pathKey(m[1]) : '']: e.message }
})
const errs = computed(() => ({ ...propError.value, ...errors.value }))

function validate(): boolean {
  const mode = props.mode === 'new' ? 'new' : props.mode === 'draft' ? 'draft' : 'change'
  errors.value = validateMealForm(value.value, mode, base ?? null)
  if (value.value.components !== null && componentsInvalid.value) errors.value.components = COMPONENTS_INVALID_MESSAGE
  return Object.keys(errors.value).length === 0
}

function fail(e: unknown) {
  if (e instanceof AmendmentAlreadyApplied) {
    // 上一次的修改其實已生效：提示並關閉，讓列表重新載入目前的值
    showNotice(e.message)
    emit('saved')
    return
  }
  if (e instanceof ApiError) {
    // 欄位路徑取 set. 之後的部分對應表單欄位；明細各項的錯誤顯示在明細區
    const f = e.field ?? ''
    const m = /(?:^|\.)set\.(.+)$/.exec(f)
    const key = m ? pathKey(m[1]) : f.includes('components') ? 'components' : formKey(f.split('.').pop() ?? '')
    errors.value = { ...errors.value, [key]: e.message }
  } else showError(e)
}

// 儲存中關閉面板後表單已卸載，錯誤無處顯示，改用通知
let unmounted = false
onBeforeUnmount(() => {
  unmounted = true
})

async function saveDraft() {
  const ev = props.event
  const diet = ev?.payload?.diet
  if (!ev || !diet || props.index === undefined || !base) return
  const edited = draftEntryFromForm(value.value, base)
  const entries = (diet.entries ?? []).map((x, i) => draftEntryInput(i === props.index ? edited : x))
  // 事件的 occurred_on 等於第一筆紀錄的台北日期
  const occurredOn = props.index === 0 ? toTaipeiLocal(edited.eaten_at).slice(0, 10) || ev.occurred_on : ev.occurred_on
  await api('PUT', `/v1/events/${ev.id}`, {
    kind: ev.kind,
    occurred_on: occurredOn,
    note: ev.note,
    source: ev.source,
    payload: { ...ev.payload, diet: { ...diet, entries } },
  })
}

// 已建立但尚未確認成功的修改提案草稿；重試時沿用，避免產生多個草稿
const amendment = useAmendmentCommit()

// 與 base 比較，組出修改提案的 set（posted 與 amendment 共用）
function buildSet(): Record<string, unknown> {
  if (!base || !init) return {}
  return buildMealSet(value.value, base, init, props.mode === 'amendment' ? props.originalSet : undefined)
}

async function savePosted() {
  if (!props.entry?.id) return
  const set = buildSet()
  if (Object.keys(set).length === 0) {
    await amendment.abandon()
    return
  }
  await commitAmendment({ diet: { amendments: [{ target_id: props.entry.id, set }] } })
}

const commitAmendment = (payload: unknown) => amendment.commit('meal_amendment', payload)

const confirmVoid = ref(false)
async function voidEntry() {
  const id = props.entry?.id
  if (saving.value || !id) return
  saving.value = true
  try {
    await commitAmendment({ diet: { amendments: [{ target_id: id, void: true }] } })
    confirmVoid.value = false
    emit('saved')
  } catch (e) {
    confirmVoid.value = false
    fail(e)
  } finally {
    saving.value = false
  }
}

function manualSnapshot(): MealSnapshot {
  const id = value.value.food?.id
  return { value: value.value, food: id ? (cachedFood(id) ?? null) : null }
}

async function submitNew() {
  const manual = props.manual
  if (!manual || manual.busy.value) return
  const v = value.value
  try {
    const outcome = await manual.submit(
      {
        kind: 'meal',
        occurred_on: v.eaten_at.slice(0, 10),
        note: '',
        payload: { diet: { entries: [newEntryFromForm(v)] } },
      },
      manualSnapshot(),
    )
    if (outcome === 'stale') showNotice(STALE_MESSAGE)
    emit('saved')
  } catch (e) {
    if (isFormError(e) && !unmounted) {
      const m = /^entries\[0\]\.(.+)$/.exec(e.field ?? '')
      errors.value = { [m ? pathKey(m[1]) : '']: e.message }
    } else showError(e)
  }
}

async function submit() {
  if (saving.value || isBusy.value || !validate()) return
  if (props.mode === 'new') {
    await submitNew()
    return
  }
  if (props.mode === 'amendment') {
    const set = buildSet()
    if (Object.keys(set).length === 0) errors.value = { '': '與目前內容相同' }
    else emit('submit-set', set)
    return
  }
  saving.value = true
  try {
    if (props.mode === 'draft') await saveDraft()
    else await savePosted()
    emit('saved')
  } catch (e) {
    fail(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <MealFields
      v-model="value"
      :errors="errs"
      :disabled="saving || isBusy"
      :new-foods="newFoods"
      :original="base ? { name: base.name } : undefined"
      @invalid="componentsInvalid = !!$event"
    />
    <p v-if="errs['']" class="err" role="alert">{{ errs[''] }}</p>
    <div class="actions">
      <slot name="extra" />
      <Button v-if="mode === 'posted' && entry?.id" variant="secondary" data-testid="void-open" @click="confirmVoid = true">作廢</Button>
      <Button variant="secondary" :disabled="saving || isBusy" @click="emit('cancel')">取消</Button>
      <Button type="submit" :disabled="saving || isBusy">儲存</Button>
    </div>
    <Sheet v-model="confirmVoid" title="作廢飲食紀錄">
      <p class="confirm-text">確定要作廢「{{ value.name }}」？</p>
      <div class="actions">
        <Button variant="secondary" @click="confirmVoid = false">取消</Button>
        <Button :disabled="saving" data-testid="void-confirm" @click="voidEntry">確認作廢</Button>
      </div>
    </Sheet>
  </form>
</template>

<style scoped>
.form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.confirm-text {
  margin: 0 0 16px;
  line-height: 1.6;
}
.err {
  margin: 0;
  color: var(--danger);
  font-size: var(--fs-md);
}
.actions {
  display: flex;
  gap: 10px;
  justify-content: flex-end;
}
</style>
