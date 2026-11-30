<script lang="ts">
import type { Food } from '../lib/diet'

// 新增模式送出結果不明時保留的表單內容，重開時還原
export interface MealSnapshot {
  form: {
    eaten_at: string
    meal_tag: string
    name: string
    quantity: string
    unit: string
    note: string
    nutrients: Nutrients
  }
  food: Food | null
  custom: boolean
  // 最後挑的食品名稱；「改為自訂」清掉食品後，品名規則仍以它為準
  lastFoodName?: string
}
</script>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, shallowRef, useId, watch } from 'vue'
import { api, ApiError } from '../lib/api'
import { AmendmentAlreadyApplied, useAmendmentCommit } from '../lib/amendments'
import { fromTaipeiLocal, toTaipeiLocal } from '../lib/dates'
import {
  amendComponentInput,
  componentInput,
  draftEntryInput,
  isPositiveDecimal,
  MEAL_TAG_LABEL,
  NUTRIENTS,
  nutrientsFor,
  scaleDecimal,
  type MealComponent,
  type Nutrients,
} from '../lib/diet'
import type { DietEntry, EventDoc } from '../lib/events'
import { isFormError, STALE_MESSAGE, type useManualCreate } from '../lib/manualCreate'
import { showError, showNotice } from '../lib/notice'
import Button from './Button.vue'
import FoodPicker from './FoodPicker.vue'
import FormField from './FormField.vue'
import MealComponentsEditor from './MealComponentsEditor.vue'
import Sheet from './Sheet.vue'

// draft：修改草稿中的一筆，整份 payload 以 PUT 寫回（需 event 與 index）。
// posted：修改已入帳的紀錄，建立 meal_amendment 後立即確認。
// amendment：修改提案草稿中的一項：entry 為套用提案後的內容（初始值），current 為比較基準；
// 不呼叫任何 API，算出 set 後以 submit-set 交給上層送出。
// new：手動新增一筆已確認的紀錄，可從食品資料庫挑食品；送出由上層傳入的 manual 負責。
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

const init: DietEntry = props.entry ?? {
  eaten_at: new Date().toISOString(),
  meal_tag: null,
  name: '',
  food_id: null,
  quantity: null,
  unit: null,
  nutrients: Object.fromEntries(NUTRIENTS.map((n) => [n.key, '0'])) as Nutrients,
  source: 'user',
  note: '',
}
// base 為比較基準：修改提案時為目前內容，其餘與初始內容相同
const base: DietEntry = props.mode === 'amendment' && props.current ? props.current : init

// 新增模式：上一次送出結果不明時，以保留的內容初始化
const snap = props.mode === 'new' ? (props.manual?.restore.value ?? null) : null
const form = reactive({
  eaten_at: toTaipeiLocal(init.eaten_at),
  meal_tag: init.meal_tag ?? '',
  name: init.name,
  quantity: init.quantity ?? '',
  unit: init.unit ?? '',
  note: init.note ?? '',
  nutrients: { ...init.nutrients } as Nutrients,
  ...snap?.form,
})
// 營養素鎖定看初始內容：提案已改成自訂營養時預覽沒有食物，不鎖定
const hasFood = !!(init.food_id || init.food_ref)
const custom = ref(snap?.custom ?? false)
// 新增模式挑選的食品；沒挑時為 null
const food = shallowRef<Food | null>(snap?.food ?? null)
// 「改為自訂」會清掉食品；品名是否沿用上一個食品名稱以最後挑的食品為準
let lastFoodName = snap?.lastFoodName ?? snap?.food?.name
const foodLabelId = `meal-food-${useId()}`
const picking = ref(false)
const locked = computed(() => (props.mode === 'new' ? !!food.value && !custom.value : hasFood && !custom.value))
const isBusy = computed(() => !!props.busy || !!props.manual?.busy.value)
const zeroNutrients = () => Object.fromEntries(NUTRIENTS.map((n) => [n.key, '0'])) as Nutrients
// 依食品與份量即時預覽營養；鎖定時營養欄顯示預覽值
const preview = computed(() => (food.value ? nutrientsFor(food.value, form.quantity.trim(), form.unit) : null))
watch(preview, (p) => {
  if (props.mode === 'new' && locked.value) form.nutrients = p ? { ...p } : zeroNutrients()
})
const unitOptions = computed(() => (food.value ? [food.value.base_unit, ...(food.value.units ?? []).map((u) => u.name)] : []))

// 改為自訂：取消引用食品，品名、數量、單位與營養保留
function toCustom() {
  food.value = null
  picking.value = false
  custom.value = true
}

function pickFood(f: Food) {
  if (form.name.trim() === '' || form.name === lastFoodName) form.name = f.name
  lastFoodName = f.name
  food.value = f
  custom.value = false
  picking.value = false
  form.quantity = f.base_amount
  form.unit = f.base_unit
  form.nutrients = nutrientsFor(f, f.base_amount, f.base_unit) ?? zeroNutrients()
}
const saving = ref(false)
const errors = ref<Record<string, string>>({})
// 表單上有欄位的錯誤顯示在欄位下，其他顯示在表單底部（鍵為空字串）
const propError = computed<Record<string, string>>(() => {
  const e = props.error
  if (!e) return {}
  const m = /^set\.([a-z_]+)(?:\.([a-z_]+))?/.exec(e.field ?? '')
  const key = m ? (m[1] === 'nutrients' ? (m[2] ?? '') : m[1]) : ''
  const onForm = ['eaten_at', 'meal_tag', 'name', 'quantity', 'unit', 'note'].includes(key) || NUTRIENTS.some((n) => n.key === key)
  return { [onForm ? key : '']: e.message }
})
const errs = computed(() => ({ ...propError.value, ...errors.value }))

// 有拆解明細的紀錄：營養為明細加總，以明細編輯取代營養素欄位
const hasComponents = !!init.components?.length
const components = ref<MealComponent[]>(init.components ?? [])
const componentsInvalid = ref(false)
// 份量換算的基準：最後一次手動編輯後的明細與當時的份量；份量變動時明細依新舊份量等比例換算（與後端修改提案規則相同）
let anchor = { list: components.value, quantity: init.quantity ?? '' }
// 目前明細所對應的份量（最後一次有效的份量）；份量欄暫時無效時，手動編輯的明細仍以它為基準
let shownQuantity = init.quantity ?? ''

function onComponents(list: MealComponent[]) {
  components.value = list
  const q = form.quantity.trim()
  anchor = { list, quantity: isPositiveDecimal(q) ? q : shownQuantity }
}

watch(
  () => form.quantity,
  (v) => {
    const q = v.trim()
    if (!hasComponents || !isPositiveDecimal(q) || !isPositiveDecimal(anchor.quantity) || form.unit.trim() !== (init.unit ?? '')) return
    const old = anchor.quantity
    shownQuantity = q
    components.value =
      q === old
        ? [...anchor.list]
        : anchor.list.map((c) => ({
            ...c,
            quantity: scaleDecimal(c.quantity, q, old),
            nutrients: Object.fromEntries(
              NUTRIENTS.map((n) => [n.key, scaleDecimal(c.nutrients[n.key], q, old)]),
            ) as Nutrients,
          }))
  },
)

const inputsOf = (list: MealComponent[]) => list.map(componentInput)
function componentsChanged(): boolean {
  return JSON.stringify(inputsOf(components.value)) !== JSON.stringify(inputsOf(base.components ?? []))
}

// 營養素是否被手動改過：以初始內容為準（修改提案中，預覽因份量換算出的差異不算手動修改）
function nutrientsChanged(): boolean {
  return NUTRIENTS.some((n) => form.nutrients[n.key].trim() !== String(init.nutrients[n.key]))
}

function validate(): boolean {
  errors.value = {}
  if (hasComponents && componentsInvalid.value) errors.value.components = 'invalid'
  if (form.name.trim() === '') errors.value.name = '請輸入品名'
  if (form.eaten_at === '') errors.value.eaten_at = '請選擇時間'
  // 已入帳紀錄的修改不能把份量或單位清空（後端只允許清空餐別與備註）
  if (props.mode === 'new') {
    const q = form.quantity.trim()
    if (locked.value && q === '') errors.value.quantity = '請輸入數量'
    else if (q !== '' && !isPositiveDecimal(q)) errors.value.quantity = '數量必須是正數'
    if (locked.value && form.unit.trim() === '') errors.value.unit = '請輸入單位'
  } else if (props.mode !== 'draft') {
    if (base.quantity && form.quantity.trim() === '') errors.value.quantity = '請輸入數量'
    if (base.unit && form.unit.trim() === '') errors.value.unit = '請輸入單位'
  }
  return Object.keys(errors.value).length === 0
}

function trimmedNutrients(): Nutrients {
  return Object.fromEntries(NUTRIENTS.map((n) => [n.key, form.nutrients[n.key].trim() || '0'])) as Nutrients
}

function fail(e: unknown) {
  if (e instanceof AmendmentAlreadyApplied) {
    // 上一次的修改其實已生效：提示並關閉，讓列表重新載入目前的值
    showNotice(e.message)
    emit('saved')
    return
  }
  if (e instanceof ApiError) {
    // 明細的錯誤沒有對應的表單欄位，顯示在表單底部
    const key = e.field?.includes('components') ? '' : (e.field?.split('.').pop() ?? '')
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
  if (!ev || !diet || props.index === undefined) return
  const edited: DietEntry = {
    ...base,
    eaten_at: fromTaipeiLocal(form.eaten_at),
    meal_tag: form.meal_tag || null,
    name: form.name.trim(),
    quantity: form.quantity.trim() || null,
    unit: form.unit.trim() || null,
    note: form.note,
  }
  if (hasComponents) {
    edited.components = components.value
  } else if (!locked.value) {
    if (custom.value || nutrientsChanged()) {
      edited.nutrients = trimmedNutrients()
      edited.food_id = null
      edited.food_ref = null
      edited.source = 'user'
    } else if (
      !hasFood &&
      base.quantity &&
      edited.quantity &&
      edited.quantity !== base.quantity &&
      edited.unit === base.unit
    ) {
      // 沒有引用食物、未手動改營養素、單位不變：營養素依新舊份量等比例換算（與後端修改提案規則相同）
      const q = edited.quantity
      const old = base.quantity
      edited.nutrients = Object.fromEntries(
        NUTRIENTS.map((n) => [n.key, scaleDecimal(String(base.nutrients[n.key]), q, old)]),
      ) as Nutrients
    }
  }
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
  const set: Record<string, unknown> = {}
  const when = fromTaipeiLocal(form.eaten_at)
  if (toTaipeiLocal(when) !== toTaipeiLocal(base.eaten_at)) set.eaten_at = when
  if ((form.meal_tag || null) !== base.meal_tag) set.meal_tag = form.meal_tag || null
  if (form.name.trim() !== base.name) set.name = form.name.trim()
  if ((form.quantity.trim() || null) !== base.quantity) set.quantity = form.quantity.trim() || null
  if ((form.unit.trim() || null) !== base.unit) set.unit = form.unit.trim() || null
  if (form.note !== (base.note ?? '')) set.note = form.note
  if (hasComponents) {
    // 送出已換算好的整份明細（含份量變動造成的換算），畫面與後端結果一致
    if (componentsChanged()) set.components = components.value.map(amendComponentInput)
  } else if (!locked.value && (custom.value || nutrientsChanged())) set.nutrients = trimmedNutrients()
  // 修改提案：原本 set 已有的內容沿用，不因表單沒動而遺失
  const orig = props.mode === 'amendment' ? props.originalSet : undefined
  if (orig) {
    if (!hasComponents && !locked.value) {
      if (orig.nutrients !== undefined) set.nutrients = trimmedNutrients()
      // 有明細的紀錄改為直接營養時，後端要求同時指定空陣列的 components
      if (Array.isArray(orig.components) && orig.components.length === 0) set.components = []
    }
    if (orig.eaten_at !== undefined && toTaipeiLocal(when) === toTaipeiLocal(init.eaten_at)) set.eaten_at = orig.eaten_at
  }
  return set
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

const ENTRY_FIELDS: string[] = ['eaten_at', 'meal_tag', 'name', 'quantity', 'unit', 'note', ...NUTRIENTS.map((n) => n.key)]

function manualSnapshot(): MealSnapshot {
  return {
    form: { ...form, nutrients: { ...form.nutrients } },
    food: food.value,
    custom: custom.value,
    lastFoodName,
  }
}

async function submitNew() {
  const manual = props.manual
  if (!manual || manual.busy.value) return
  const entry: Record<string, unknown> = {
    eaten_at: fromTaipeiLocal(form.eaten_at),
    meal_tag: form.meal_tag || null,
    name: form.name.trim(),
  }
  if (locked.value && food.value) {
    Object.assign(entry, { food_id: food.value.id, quantity: form.quantity.trim(), unit: form.unit.trim() })
  } else {
    Object.assign(entry, {
      food_id: null,
      quantity: form.quantity.trim() || null,
      unit: form.unit.trim() || null,
      nutrients: trimmedNutrients(),
      source: 'user',
    })
  }
  entry.note = form.note
  try {
    const outcome = await manual.submit(
      { kind: 'meal', occurred_on: form.eaten_at.slice(0, 10), note: '', payload: { diet: { entries: [entry] } } },
      manualSnapshot(),
    )
    if (outcome === 'stale') showNotice(STALE_MESSAGE)
    emit('saved')
  } catch (e) {
    if (isFormError(e) && !unmounted) {
      const m = /^entries\[0\]\.(.+)$/.exec(e.field ?? '')
      const last = m ? m[1].split('.').pop()! : ''
      const key = last === 'food_id' ? 'food' : ENTRY_FIELDS.includes(last) ? last : ''
      errors.value = { [key]: e.message }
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
    <FormField label="時間" :error="errs.eaten_at">
      <input v-model="form.eaten_at" type="datetime-local" name="eaten_at" :aria-invalid="!!errs.eaten_at" />
    </FormField>
    <FormField label="餐別" :error="errs.meal_tag">
      <select v-model="form.meal_tag" name="meal_tag">
        <option value="">未指定</option>
        <option v-for="(label, k) in MEAL_TAG_LABEL" :key="k" :value="k">{{ label }}</option>
      </select>
    </FormField>
    <div v-if="mode === 'new'" class="ff-food">
      <span :id="foodLabelId" class="lbl">食品</span>
      <FoodPicker
        v-if="!food || picking"
        :page-size="8"
        :labelledby="foodLabelId"
        scope="all"
        :hide-cancel="!food"
        :disabled="isBusy"
        @pick="pickFood"
        @cancel="picking = false"
      />
      <p v-else class="lock">
        <span>{{ food.name }}（{{ food.owner === 'tfda' ? '衛福部' : '我的食品' }}）</span>
        <span class="food-actions">
          <Button variant="secondary" :disabled="isBusy" @click="toCustom">改為自訂</Button>
          <Button variant="secondary" :disabled="isBusy" @click="picking = true">更換</Button>
        </span>
      </p>
      <p v-if="errs.food" class="err" role="alert">{{ errs.food }}</p>
    </div>
    <FormField label="品名" :error="errs.name">
      <input v-model="form.name" type="text" name="name" :aria-invalid="!!errs.name" />
    </FormField>
    <div class="pair">
      <FormField label="數量" :error="errs.quantity">
        <input v-model="form.quantity" type="text" inputmode="decimal" name="quantity" :aria-invalid="!!errs.quantity" />
      </FormField>
      <FormField label="單位" :error="errs.unit">
        <select v-if="mode === 'new' && food" v-model="form.unit" name="unit" :aria-invalid="!!errs.unit">
          <option v-for="u in unitOptions" :key="u" :value="u">{{ u }}</option>
        </select>
        <input v-else v-model="form.unit" type="text" name="unit" :aria-invalid="!!errs.unit" />
      </FormField>
    </div>

    <fieldset v-if="hasComponents" class="nutrients">
      <legend>明細</legend>
      <MealComponentsEditor
        :model-value="components"
        :entry-name="form.name.trim() || base.name"
        :disabled="saving || isBusy"
        @update:model-value="onComponents"
        @invalid="componentsInvalid = $event"
      />
    </fieldset>
    <fieldset v-else class="nutrients">
      <legend>營養素</legend>
      <p v-if="locked" class="lock">
        <span>依食品資料庫計算</span>
        <Button v-if="mode !== 'new'" variant="secondary" :disabled="saving || isBusy" @click="custom = true">改成自訂營養</Button>
      </p>
      <FormField v-for="n in NUTRIENTS" :key="n.key" :label="`${n.label}（${n.unit}）`" :error="errs[n.key]">
        <input
          v-model="form.nutrients[n.key]"
          type="text"
          inputmode="decimal"
          :name="`nutrient_${n.key}`"
          :disabled="locked || isBusy"
        />
      </FormField>
    </fieldset>

    <FormField label="備註" :error="errs.note">
      <input v-model="form.note" type="text" name="note" />
    </FormField>
    <p v-if="errs['']" class="err" role="alert">{{ errs[''] }}</p>
    <div class="actions">
      <slot name="extra" />
      <Button v-if="mode === 'posted' && entry?.id" variant="secondary" data-testid="void-open" @click="confirmVoid = true">作廢</Button>
      <Button variant="secondary" :disabled="saving || isBusy" @click="emit('cancel')">取消</Button>
      <Button type="submit" :disabled="saving || isBusy">儲存</Button>
    </div>
    <Sheet v-model="confirmVoid" title="作廢飲食紀錄">
      <p class="confirm-text">確定要作廢「{{ form.name }}」？</p>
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
.pair {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
.nutrients {
  display: flex;
  flex-direction: column;
  gap: 10px;
  border: 0;
  padding: 0;
  margin: 0;
  min-width: 0;
}
.nutrients legend {
  padding: 0;
  margin-bottom: 8px;
  font-size: var(--fs-body-sm);
  font-weight: 600;
}
.lock {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin: 0;
  font-size: var(--fs-body-sm);
  color: var(--text-muted);
}
.confirm-text {
  margin: 0 0 16px;
  line-height: 1.6;
}
.ff-food {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.lbl {
  font-size: var(--fs-body-sm);
  font-weight: 600;
}
.food-actions {
  display: flex;
  gap: 8px;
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
input,
select {
  min-height: var(--tap);
  padding: 0 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  background: var(--bg);
  color: var(--text);
  font: inherit;
}
input[aria-invalid='true'] {
  border-color: var(--danger);
}
input:disabled {
  background: var(--bg-subtle);
  color: var(--text-muted);
}
</style>
