<script setup lang="ts">
import { computed, onMounted, reactive, ref, useId, watch } from 'vue'
import {
  formatNutrient,
  componentFor,
  isPositiveDecimal,
  NUTRIENTS,
  replacementAmount,
  saveAsRecipe,
  scaleComponent,
  scaleDecimal,
  sumComponents,
  type Food,
  type MealComponent,
  type Nutrients,
} from '../lib/diet'
import { errorMessage } from '../lib/notice'
import { SOURCE_LABEL } from '../views/settings/foodLabels'
import Button from './Button.vue'
import FoodPicker from './FoodPicker.vue'
import FormField from './FormField.vue'
import FrozenTable from './FrozenTable.vue'
import TruncatedName from './TruncatedName.vue'

const props = defineProps<{ modelValue: MealComponent[]; entryName: string; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [list: MealComponent[]]; invalid: [invalid: boolean] }>()

const MAX_COMPONENTS = 30

// 一列明細：comp 為最後一次有效的內容；用量一律以 origin（載入或新增時的用量與營養）換算，改回原值時數字不漂移
interface Row {
  key: number
  comp: MealComponent
  qty: string
  error: string
  dirty: boolean
  origin: { quantity: string; nutrients: Nutrients }
}

let nextKey = 0
// 錯誤訊息的 id 前綴：同頁多個編輯器時不重複
const uid = `mce-${useId()}`
const errId = (r: Row) => `${uid}-err-${r.key}`
function rowOf(c: MealComponent): Row {
  return { key: nextKey++, comp: c, qty: c.quantity, error: '', dirty: false, origin: { quantity: c.quantity, nutrients: c.nutrients } }
}

const rows = ref<Row[]>(props.modelValue.map(rowOf))
// 自己 emit 出去又被父層傳回的清單不重建，保留各列的換算基準
let emitted: MealComponent[] | null = null
watch(
  () => props.modelValue,
  (v) => {
    if (v !== emitted) rows.value = v.map(rowOf)
  },
)

function publish() {
  emitted = rows.value.map((r) => r.comp)
  emit('update:modelValue', emitted)
}

const invalid = computed(() => rows.value.some((r) => r.error !== ''))
watch(invalid, (v) => emit('invalid', v))

const total = computed(() => sumComponents(rows.value.map((r) => r.comp)))

// 替換後用量待確認的列，由父層保存（草稿寫回後編輯器會重建）。
// 以「位置:食品」記：寫回失敗回到原內容時，原本那項的食品不同，不會被標示。修改用量或再次替換後解除。
const reviewRows = defineModel<string[]>('reviewRows', { default: () => [] })
const rowFoodKey = (i: number) => `${i}:${rows.value[i]?.comp.food_id ?? ''}`
const needsReview = (i: number) => reviewRows.value.includes(rowFoodKey(i))
function setReview(i: number, on: boolean) {
  const rest = reviewRows.value.filter((k) => !k.startsWith(`${i}:`))
  if (on || rest.length !== reviewRows.value.length) reviewRows.value = on ? [...rest, rowFoodKey(i)] : rest
}

// 面板關閉或替換後要取得焦點的元素（data-focus）：add 為「＋ 加一項」、replace:位置 為替換鈕、qty:位置:食品 為用量框。
// 由父層保存：草稿寫回期間編輯器停用、寫回後重建，等重新可操作時才聚焦；目標已不存在（例如寫回失敗換回原食品）就放棄。
const focusTarget = defineModel<string | null>('focusTarget', { default: null })
const root = ref<HTMLElement | null>(null)
function applyFocus() {
  const target = focusTarget.value
  if (!target || props.disabled || !root.value) return
  const el = root.value.querySelector<HTMLElement>(`[data-focus="${target}"]`)
  focusTarget.value = null
  if (!el) return
  el.focus()
  if (el instanceof HTMLInputElement) el.select()
}
onMounted(applyFocus)
watch([focusTarget, () => props.disabled], applyFocus, { flush: 'post' })

// 替換中的那一列（以 Row.key 找回，刪除前面的列後仍對應同一筆）
const replacingRow = computed(() => rows.value.find((r) => r.key === replacing.value) ?? null)
const errorRows = computed(() => rows.value.filter((r) => r.error !== ''))
const OTHER_NUTRIENTS = NUTRIENTS.slice(1)

const QTY_ERROR = '請輸入大於 0 的數量'

function onQuantity(r: Row, value: string) {
  r.qty = value
  setReview(rows.value.indexOf(r), false)
  if (!isPositiveDecimal(value)) {
    r.error = QTY_ERROR
    return
  }
  r.error = ''
  const q = value.trim()
  const nutrients = Object.fromEntries(
    NUTRIENTS.map((n) => [n.key, scaleDecimal(r.origin.nutrients[n.key], q, r.origin.quantity)]),
  ) as Nutrients
  r.comp = { ...r.comp, quantity: q, nutrients }
  r.dirty = true
}

// 用量在輸入完成（change）時才通知父層：草稿卡片每次通知都會寫回，不在每個按鍵送出
function commitQuantity(r: Row) {
  if (r.error !== '' || !r.dirty) return
  r.dirty = false
  publish()
}

function remove(i: number) {
  if (rows.value[i]?.key === replacing.value) replacing.value = null
  rows.value.splice(i, 1)
  if (reviewRows.value.length) {
    reviewRows.value = reviewRows.value.flatMap((k) => {
      const [pos, food] = [Number(k.slice(0, k.indexOf(':'))), k.slice(k.indexOf(':') + 1)]
      if (pos === i) return []
      return [`${pos > i ? pos - 1 : pos}:${food}`]
    })
  }
  publish()
}

function append(c: MealComponent) {
  if (props.disabled) return
  rows.value.push(rowOf(c))
  publish()
  cancelAdd()
}

// 加一項：搜尋（我的與衛福部）或手動輸入；替換：同一個搜尋面板。同時只開一個面板
const adding = ref<'none' | 'search' | 'manual'>('none')
const replacing = ref<number | null>(null) // 正在替換的列（Row.key）

function closeAdd() {
  adding.value = 'none'
}

// 關閉加一項面板（取消或加入後），焦點回到「＋ 加一項」
function cancelAdd() {
  closeAdd()
  focusTarget.value = 'add'
}

function cancelReplace(r: Row) {
  replacing.value = null
  focusTarget.value = `replace:${rows.value.indexOf(r)}`
}

function openAdd() {
  replacing.value = null
  adding.value = 'search'
}

function openReplace(r: Row) {
  closeAdd()
  replacing.value = replacing.value === r.key ? null : r.key
}

// 換成食品 f：原單位在 f 可用時保留用量，否則改用加一項的預設用量並標示待確認（聚焦、全選用量框）
function replace(r: Row, f: Food) {
  if (props.disabled) return
  const quantity = r.error === '' ? r.qty.trim() : r.comp.quantity
  const fallback = { quantity: f.owner === 'tfda' ? '100' : f.base_amount, unit: f.base_unit }
  const amount = replacementAmount(f, quantity, r.comp.unit, fallback)
  const c = componentFor(r.comp, f, amount.quantity, amount.unit)
  if (!c) return
  const i = rows.value.indexOf(r)
  r.comp = c
  r.qty = c.quantity
  r.error = ''
  r.dirty = false
  r.origin = { quantity: c.quantity, nutrients: c.nutrients }
  replacing.value = null
  setReview(i, amount.needsReview)
  focusTarget.value = amount.needsReview ? `qty:${rowFoodKey(i)}` : `replace:${i}`
  publish()
}

function pick(f: Food) {
  const blank: MealComponent = {
    name: f.name,
    food_id: f.id,
    food_name: f.name,
    owner: f.owner,
    quantity: f.base_amount,
    unit: f.base_unit,
    nutrients: f.nutrients,
    source: f.source,
  }
  append(scaleComponent(blank, f, f.owner === 'tfda' ? '100' : f.base_amount))
}

const blankManual = () => ({
  name: '',
  quantity: '',
  unit: '',
  nutrients: Object.fromEntries(NUTRIENTS.map((n) => [n.key, ''])) as Nutrients,
})
const manual = reactive(blankManual())
const manualErrors = ref<Record<string, string>>({})
const DECIMAL = /^(?:\d+(?:\.\d*)?|\.\d+)$/

function openManual() {
  Object.assign(manual, blankManual())
  manualErrors.value = {}
  adding.value = 'manual'
}

function addManual() {
  const errs: Record<string, string> = {}
  const name = manual.name.trim()
  const unit = manual.unit.trim()
  if (name === '') errs.name = '請輸入名稱'
  else if (name.length > 100) errs.name = '名稱不得超過 100 字'
  if (!isPositiveDecimal(manual.quantity)) errs.quantity = QTY_ERROR
  if (unit === '') errs.unit = '請輸入單位'
  else if (unit.length > 20) errs.unit = '單位不得超過 20 字'
  for (const n of NUTRIENTS) {
    const v = manual.nutrients[n.key].trim()
    if (v !== '' && !DECIMAL.test(v)) errs[n.key] = '請輸入數值'
  }
  manualErrors.value = errs
  if (Object.keys(errs).length) return
  append({
    name,
    food_id: null,
    food_name: null,
    owner: null,
    quantity: manual.quantity.trim(),
    unit,
    nutrients: Object.fromEntries(NUTRIENTS.map((n) => [n.key, manual.nutrients[n.key].trim() || '0'])) as Nutrients,
    source: 'user',
  })
}

// 存成組合：採用畫面上的明細（含尚未寫回的修改）
const recipeOpen = ref(false)
const recipeName = ref('')
const recipeError = ref('')
const recipeSaving = ref(false)
const recipeSaved = ref(false)

function openRecipe() {
  recipeName.value = props.entryName
  recipeError.value = ''
  recipeSaved.value = false
  recipeOpen.value = true
}

async function submitRecipe() {
  if (recipeSaving.value || invalid.value || props.disabled) return
  const name = recipeName.value.trim()
  if (name === '') {
    recipeError.value = '請輸入組合名稱'
    return
  }
  recipeSaving.value = true
  recipeError.value = ''
  try {
    await saveAsRecipe(name, rows.value.map((r) => r.comp))
    recipeOpen.value = false
    recipeSaved.value = true
  } catch (e) {
    recipeError.value = errorMessage(e)
  } finally {
    recipeSaving.value = false
  }
}
</script>

<template>
  <div ref="root" class="mce">
    <FrozenTable :label="`${entryName} 明細`">
      <thead>
        <tr>
          <th class="fz name-col">品項</th>
          <th class="num hot">
            <span class="nh"><span>熱量</span><span class="nu">kcal</span></span>
          </th>
          <th>份量</th>
          <th v-for="n in OTHER_NUTRIENTS" :key="n.key" class="num">
            <span class="nh"><span>{{ n.label }}</span><span class="nu">{{ n.unit }}</span></span>
          </th>
          <th>來源</th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="(r, i) in rows"
          :key="r.key"
          data-testid="component-row"
          :data-replacing="replacing === r.key || undefined"
        >
          <td class="fz name-col">
            <div class="mce-item">
              <button
                type="button"
                class="mce-x"
                data-testid="component-replace"
                :data-focus="`replace:${i}`"
                :aria-label="`替換 ${r.comp.name}`"
                :aria-expanded="replacing === r.key"
                :disabled="disabled"
                @click="openReplace(r)"
              >
                <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M17 2l4 4-4 4" />
                  <path d="M3 11v-1a4 4 0 0 1 4-4h14" />
                  <path d="M7 22l-4-4 4-4" />
                  <path d="M21 13v1a4 4 0 0 1-4 4H3" />
                </svg>
              </button>
              <button
                type="button"
                class="mce-x"
                data-testid="component-remove"
                :aria-label="`刪除 ${r.comp.name}`"
                :disabled="disabled || rows.length <= 1"
                @click="remove(i)"
              >
                <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M3 6h18" />
                  <path d="M8 6V4h8v2" />
                  <path d="M19 6l-1 14H6L5 6" />
                  <path d="M10 11v6" />
                  <path d="M14 11v6" />
                </svg>
              </button>
              <TruncatedName :text="r.comp.name" />
            </div>
          </td>
          <td class="num hot" data-col="energy">{{ formatNutrient(r.comp.nutrients.energy) }}</td>
          <td>
            <span class="mce-qty">
              <input
                :value="r.qty"
                type="text"
                inputmode="decimal"
                :aria-label="`${r.comp.name} 用量`"
                :aria-invalid="!!r.error"
                :aria-describedby="r.error ? errId(r) : undefined"
                :data-focus="`qty:${rowFoodKey(i)}`"
                :data-review="needsReview(i) || undefined"
                :disabled="disabled"
                @input="onQuantity(r, ($event.target as HTMLInputElement).value)"
                @change="commitQuantity(r)"
                @keydown.enter.prevent="commitQuantity(r)"
              />
              <span class="mce-unit">{{ r.comp.unit }}</span>
            </span>
          </td>
          <td v-for="n in OTHER_NUTRIENTS" :key="n.key" class="num" :data-col="n.key">
            {{ formatNutrient(r.comp.nutrients[n.key]) }}
          </td>
          <td><span class="mce-chip">{{ SOURCE_LABEL[r.comp.source] ?? r.comp.source }}</span></td>
        </tr>
        <tr class="mce-sum" data-testid="components-total">
          <td class="fz name-col">合計</td>
          <td class="num hot" data-col="energy">{{ formatNutrient(total.energy) }}</td>
          <td></td>
          <td v-for="n in OTHER_NUTRIENTS" :key="n.key" class="num" :data-col="n.key">
            {{ formatNutrient(total[n.key]) }}
          </td>
          <td></td>
        </tr>
      </tbody>
    </FrozenTable>

    <div v-if="errorRows.length" data-testid="component-errors" role="alert">
      <ul class="mce-errors">
        <li v-for="r in errorRows" :key="r.key" :id="errId(r)">{{ r.comp.name }}：{{ r.error }}</li>
      </ul>
    </div>

    <template v-if="replacingRow">
      <p :id="`${uid}-replace-title`" class="mce-replace-title" data-testid="replace-title">替換 {{ replacingRow.comp.name }}</p>
      <FoodPicker
        class="mce-replace"
        :page-size="8"
        :labelledby="`${uid}-replace-title`"
        :disabled="disabled"
        @pick="replace(replacingRow, $event)"
        @cancel="cancelReplace(replacingRow)"
      />
    </template>

    <template v-if="adding === 'none'">
      <button
        v-if="rows.length < MAX_COMPONENTS"
        type="button"
        class="mce-add"
        data-focus="add"
        :disabled="disabled"
        @click="openAdd"
      >
        ＋ 加一項
      </button>
    </template>

    <FoodPicker v-else-if="adding === 'search'" :page-size="8" label="加一項" :disabled="disabled" @pick="pick" @cancel="cancelAdd">
      <template #actions>
        <Button variant="secondary" :disabled="disabled" @click="openManual">手動輸入</Button>
      </template>
    </FoodPicker>

    <section v-else class="mce-panel" aria-label="手動輸入">
      <FormField label="名稱" :error="manualErrors.name">
        <input v-model="manual.name" type="text" name="comp_name" :aria-invalid="!!manualErrors.name" @keydown.enter.prevent />
      </FormField>
      <div class="mce-pair">
        <FormField label="用量" :error="manualErrors.quantity">
          <input
            v-model="manual.quantity"
            type="text"
            inputmode="decimal"
            name="comp_quantity"
            :aria-invalid="!!manualErrors.quantity"
            @keydown.enter.prevent
          />
        </FormField>
        <FormField label="單位" :error="manualErrors.unit">
          <input v-model="manual.unit" type="text" name="comp_unit" :aria-invalid="!!manualErrors.unit" @keydown.enter.prevent />
        </FormField>
      </div>
      <div class="mce-nutrients">
        <FormField v-for="n in NUTRIENTS" :key="n.key" :label="`${n.label}（${n.unit}）`" :error="manualErrors[n.key]">
          <input
            v-model="manual.nutrients[n.key]"
            type="text"
            inputmode="decimal"
            :name="`comp_nutrient_${n.key}`"
            :aria-invalid="!!manualErrors[n.key]"
            @keydown.enter.prevent
          />
        </FormField>
      </div>
      <div class="mce-actions">
        <Button variant="secondary" @click="cancelAdd">取消</Button>
        <Button :disabled="disabled" @click="addManual">加入</Button>
      </div>
    </section>

    <section v-if="recipeOpen" class="mce-panel" aria-label="存成組合">
      <FormField label="組合名稱" :error="recipeError">
        <input v-model="recipeName" type="text" name="recipe_name" :aria-invalid="!!recipeError" @keydown.enter.prevent />
      </FormField>
      <div class="mce-actions">
        <Button variant="secondary" :disabled="recipeSaving" @click="recipeOpen = false">取消</Button>
        <Button :disabled="recipeSaving || disabled" @click="submitRecipe">儲存</Button>
      </div>
    </section>
    <div v-else class="mce-recipe">
      <span v-if="recipeSaved" class="mce-done" role="status">已加入食品資料庫</span>
      <Button variant="secondary" :disabled="invalid || disabled" @click="openRecipe">存成組合</Button>
    </div>
  </div>
</template>

<style scoped>
.mce {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.name-col {
  width: 9.6em;
  min-width: 9.6em;
  max-width: 9.6em;
}
.mce-item {
  display: flex;
  align-items: center;
  gap: 4px;
}
.mce-x {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  padding: 0;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  background: none;
  color: var(--text-muted);
  cursor: pointer;
}
.mce-x:disabled {
  opacity: 0.4;
  cursor: default;
}
tr[data-replacing] {
  --ft-row-bg: var(--accent-soft);
}
.mce-sum td {
  font-weight: 600;
}
.mce-qty {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.mce-qty input {
  width: 4.8rem;
  min-height: 2em;
  padding: 0 8px;
  text-align: right;
}
.mce-unit {
  font-size: var(--fs-body-sm);
  color: var(--text-muted);
}
.mce-chip {
  padding: 2px 10px;
  border-radius: var(--radius-pill);
  background: var(--bg-subtle);
  font-size: var(--fs-sm);
  color: var(--text-muted);
  white-space: nowrap;
}
.mce-replace-title {
  margin: 0;
  font-size: var(--fs-md);
  font-weight: 600;
}

.mce-errors {
  list-style: none;
  margin: 0;
  padding: 0;
  color: var(--danger);
  font-size: var(--fs-md);
}
.mce-add {
  align-self: flex-start;
  min-height: var(--tap);
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  font-weight: 600;
  cursor: pointer;
}
.mce-add:disabled {
  color: var(--text-muted);
  cursor: default;
}
.mce-panel {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-control);
}
.mce-pair {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
.mce-nutrients {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
.mce-actions,
.mce-recipe {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
}
.mce-done {
  font-size: var(--fs-body-sm);
  color: var(--accent-strong);
}
input {
  min-height: var(--tap);
  padding: 0 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  background: var(--bg);
  color: var(--text);
  font: inherit;
}
input[data-review='true'] {
  border-color: var(--warn-text);
  background: var(--warn-bg);
}
input[aria-invalid='true'] {
  border-color: var(--danger);
}
input:disabled {
  background: var(--bg-subtle);
  color: var(--text-muted);
}
</style>
