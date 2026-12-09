<script setup lang="ts">
import { computed, ref, toRaw, watch } from 'vue'
import { isPositiveDecimal, MEAL_TAG_LABEL, NUTRIENTS, type MealComponent, type NutrientKey } from '../../lib/diet'
import { cachedFood, loadFood } from '../../lib/foodCache'
import { catalogCtx } from '../../lib/items/ctx'
import { mealEntryDef } from '../../lib/items/diet'
import {
  COMPONENTS_INVALID_MESSAGE,
  isRefLocked,
  mealFormView,
  PENDING_REF_MESSAGE,
  scaleComponents,
  toComponents,
  toNutrients,
  withAmount,
  type MealFormValue,
  type NewFoodOption,
} from '../../lib/mealForm'
import FoodRefField from '../FoodRefField.vue'
import ItemField from '../ItemField.vue'
import MealComponentsEditor from '../MealComponentsEditor.vue'
import { useOriginal } from './useFieldModel'

// 飲食紀錄的受控欄位區：不保存表單值，每次輸入都送出新物件。
// 規則（引用、份量換算、明細換算）在 lib/mealForm；這裡只保存明細換算的基準。
const props = defineProps<{
  modelValue: MealFormValue
  errors?: Record<string, string>
  disabled?: boolean
  // 同一張草稿的新食品，可在品名欄以 @ 引用
  newFoods?: NewFoodOption[]
  // 原值（比較基準）；品名清空時明細編輯器沿用原品名
  original?: Partial<MealFormValue>
}>()
// invalid：還不能儲存的原因（空字串為可以儲存）：品名有待確認的引用、或明細有未完成的列
const emit = defineEmits<{ 'update:modelValue': [MealFormValue]; invalid: [string] }>()

const v = computed(() => props.modelValue)

// 子元件回報的未完成狀態合併成一個原因往上傳；明細區不在時（沒有明細）不算明細的未完成
const refPending = ref(false)
const componentsInvalid = ref(false)
const invalidReason = computed(() =>
  refPending.value
    ? PENDING_REF_MESSAGE
    : componentsInvalid.value && v.value.components !== null
      ? COMPONENTS_INVALID_MESSAGE
      : '',
)
watch(invalidReason, (r) => emit('invalid', r))
// 明細區卸載（改為引用、清空明細）時它的未完成狀態一併清除
watch(
  () => v.value.components === null,
  (none) => {
    if (none) componentsInvalid.value = false
  },
)
const err = (k: string) => props.errors?.[k]
const locked = computed(() => isRefLocked(v.value))

// 引用的食品內容：單位選單與營養即時換算用（搜尋選取時已記下，其餘依 ID 讀取）
watch(
  () => v.value.food?.id,
  (id) => {
    if (id) void loadFood(id)
  },
  { immediate: true },
)
// 食品資料庫的食品讀快取；同一張草稿的新食品用草稿中的內容
const food = computed(() => {
  const f = v.value.food
  if (f?.id) return cachedFood(f.id) ?? null
  if (f?.ref) return props.newFoods?.find((n) => n.ref === f.ref)?.food ?? null
  return null
})
const unitOptions = computed(() => {
  const f = food.value
  if (!f) return null
  const list = [f.base_unit, ...(f.units ?? []).map((u) => u.name)]
  // 紀錄原本的單位不在食品中時仍列出，不因開啟表單而改變
  if (v.value.unit && !list.includes(v.value.unit)) list.push(v.value.unit)
  return list
})

// 份量換算的基準：最後一次手動編輯後的明細與當時的份量；份量變動時明細依新舊份量等比例換算（與後端修改提案規則相同）。
// 單位與開啟時不同時不換算。外部換了值（例如彈窗切換項目）時重設基準
let anchor = { list: [] as MealComponent[], quantity: '', unit: '' }
// 目前明細所對應的份量（最後一次有效的份量）；份量欄暫時無效時，手動編輯的明細仍以它為基準
let shownQuantity = ''
let lastEmitted: MealFormValue | null = null
function resetAnchor(x: MealFormValue) {
  anchor = { list: x.components ?? [], quantity: x.quantity, unit: x.unit }
  shownQuantity = x.quantity
}
resetAnchor(props.modelValue)
watch(
  () => props.modelValue,
  (x) => {
    if (toRaw(x) !== toRaw(lastEmitted)) resetAnchor(x)
  },
)

function update(next: MealFormValue) {
  lastEmitted = next
  emit('update:modelValue', next)
}
function set(patch: Partial<MealFormValue>) {
  update({ ...v.value, ...patch })
}

function onQuantity(raw: string) {
  const next = withAmount(v.value, { quantity: raw }, food.value)
  const q = raw.trim()
  if (next.components && isPositiveDecimal(q) && isPositiveDecimal(anchor.quantity) && next.unit.trim() === anchor.unit) {
    const old = anchor.quantity
    shownQuantity = q
    next.components = q === old ? [...anchor.list] : scaleComponents(anchor.list, q, old)
  }
  update(next)
}

function onUnit(raw: string) {
  update(withAmount(v.value, { unit: raw }, food.value))
}

function onComponents(list: MealComponent[]) {
  const q = v.value.quantity.trim()
  anchor = { list, quantity: isPositiveDecimal(q) ? q : shownQuantity, unit: anchor.unit }
  set({ components: list })
}

function onNutrient(key: NutrientKey, val: string) {
  set({ nutrients: { ...v.value.nutrients, [key]: val } })
}

// 營養來源：直接填營養素或明細（拆解）。目前模式由 components 是否為 null 決定，不另外保存
const hasComponents = computed(() => v.value.components !== null)
function setMode(components: boolean) {
  if (props.disabled || components === hasComponents.value) return
  const next = components ? toComponents(v.value, food.value) : toNutrients(v.value)
  // 切換後的明細與份量成為新的換算基準
  resetAnchor(next)
  update(next)
}

const val = (e: Event) => (e.target as HTMLInputElement).value

// 原值比對：以飲食紀錄定義的欄位文字比較。份量的文字含單位，數量與單位各自只換自己的值比較；
// 還原數量、單位走與輸入相同的換算（明細、引用食品的營養）
const ctx = catalogCtx({})
const { mark, restore, patchOf, patchAt } = useOriginal({
  value: () => v.value,
  original: () => props.original,
  set,
  def: () => mealEntryDef,
  ctx: () => ctx,
  view: mealFormView,
})
// 顯示在欄位下的錯誤鍵（依目前顯示的欄位）：其餘錯誤由彈窗顯示在表單上方
defineExpose({
  errorKeys: computed(() => [
    'eaten_at',
    'meal_tag',
    'name',
    'quantity',
    'unit',
    'note',
    ...(v.value.components === null ? NUTRIENTS.map((n) => n.key) : ['components']),
  ]),
})
</script>

<template>
  <div class="form">
    <ItemField label="時間" :error="err('eaten_at')" :original="mark('eaten_at')" :disabled="disabled" @restore="restore('eaten_at')">
      <input
        :value="v.eaten_at"
        type="datetime-local"
        name="eaten_at"
        :disabled="disabled"
        :aria-invalid="!!err('eaten_at')"
        @input="set({ eaten_at: val($event) })"
      />
    </ItemField>
    <ItemField label="餐別" :error="err('meal_tag')" :original="mark('meal_tag')" :disabled="disabled" @restore="restore('meal_tag')">
      <select :value="v.meal_tag" name="meal_tag" :disabled="disabled" @change="set({ meal_tag: val($event) })">
        <option value="">未指定</option>
        <option v-for="(label, k) in MEAL_TAG_LABEL" :key="k" :value="k">{{ label }}</option>
      </select>
    </ItemField>
    <FoodRefField
      :model-value="v"
      :new-foods="newFoods"
      :has-components="v.components !== null"
      :disabled="disabled"
      :error="err('name')"
      :original="mark('name')"
      @update:model-value="update"
      @restore="restore('name')"
      @invalid="refPending = $event"
    />
    <div class="pair">
      <ItemField
        label="數量"
        :error="err('quantity')"
        :original="mark('quantity')"
        :disabled="disabled"
        @restore="onQuantity(original?.quantity ?? '')"
      >
        <input
          :value="v.quantity"
          type="text"
          inputmode="decimal"
          name="quantity"
          :disabled="disabled"
          :aria-invalid="!!err('quantity')"
          @input="onQuantity(val($event))"
        />
      </ItemField>
      <ItemField
        label="單位"
        :error="err('unit')"
        :original="mark('quantity', patchOf('unit'))"
        :disabled="disabled"
        @restore="onUnit(original?.unit ?? '')"
      >
        <select
          v-if="locked && unitOptions"
          :value="v.unit"
          name="unit"
          :disabled="disabled"
          :aria-invalid="!!err('unit')"
          @change="onUnit(val($event))"
        >
          <option v-for="u in unitOptions" :key="u" :value="u">{{ u }}</option>
        </select>
        <input
          v-else
          :value="v.unit"
          type="text"
          name="unit"
          :disabled="disabled"
          :aria-invalid="!!err('unit')"
          @input="onUnit(val($event))"
        />
      </ItemField>
    </div>

    <section class="nutrients mode-panel">
      <div class="mode" role="group" aria-label="營養來源">
        <button type="button" :aria-pressed="!hasComponents" :disabled="disabled" @click="setMode(false)">營養素</button>
        <button type="button" :aria-pressed="hasComponents" :disabled="disabled" @click="setMode(true)">明細</button>
      </div>
      <div v-if="v.components !== null" role="group" aria-label="明細" class="mode-body">
        <MealComponentsEditor
          :model-value="v.components"
          :entry-name="v.name.trim() || original?.name || ''"
          :disabled="disabled"
          @update:model-value="onComponents"
          @invalid="componentsInvalid = $event"
        />
        <p v-if="err('components')" class="err" role="alert">{{ err('components') }}</p>
      </div>
      <div v-else role="group" aria-label="營養素" class="mode-body">
        <p v-if="locked" class="lock">依食品資料庫計算</p>
        <ItemField
          v-for="n in NUTRIENTS"
          :key="n.key"
          :label="`${n.label}（${n.unit}）`"
          :error="err(n.key)"
          :original="mark(n.key, patchAt('nutrients', n.key))"
          :disabled="locked || disabled"
          @restore="restore(n.key, patchAt('nutrients', n.key))"
        >
          <input
            :value="v.nutrients[n.key]"
            type="text"
            inputmode="decimal"
            :name="`nutrient_${n.key}`"
            :disabled="locked || disabled"
            @input="onNutrient(n.key, val($event))"
          />
        </ItemField>
      </div>
    </section>

    <ItemField label="備註" :error="err('note')" :original="mark('note')" :disabled="disabled" @restore="restore('note')">
      <input :value="v.note" type="text" name="note" :disabled="disabled" @input="set({ note: val($event) })" />
    </ItemField>
  </div>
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
.mode-body {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
}
/* 營養來源切換：與手動財務表單的種類切換同樣式 */
.mode {
  display: flex;
  gap: 6px;
}
.mode button {
  flex: 1;
  min-height: var(--tap);
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-control);
  background: var(--bg);
  color: var(--text);
  font: inherit;
  font-weight: 500;
}
.mode button[aria-pressed='true'] {
  background: var(--accent);
  border-color: var(--accent);
  color: var(--on-accent);
}
.mode button:disabled {
  opacity: 0.6;
}
.err {
  margin: 0;
  color: var(--danger);
  font-size: var(--fs-md);
}
.lock {
  margin: 0;
  font-size: var(--fs-body-sm);
  color: var(--text-muted);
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
