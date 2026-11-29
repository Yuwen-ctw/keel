<script setup lang="ts">
import { computed, nextTick, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  NUTRIENTS,
  archiveFood,
  deleteFood,
  unarchiveFood,
  formatNutrient,
  getFood,
  replacementAmount,
  saveFood,
  type Food,
  type FoodInput,
  type NutrientKey,
} from '../../lib/diet'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import Button from '../../components/Button.vue'
import FoodPicker from '../../components/FoodPicker.vue'
import FormField from '../../components/FormField.vue'
import { requestReapply } from '../../lib/reapplyQueue'
import Sheet from '../../components/Sheet.vue'
import { FOOD_KINDS, SOURCE_LABEL } from './foodLabels'

const props = defineProps<{ id?: string }>()
const router = useRouter()
const back = () => router.push('/settings/foods')

interface IngRow {
  food_id: string
  name: string
  quantity: string
  unit: string
  review?: boolean // 替換後用量待確認，修改數量或單位後解除；不送出
}

const zero = (): Record<NutrientKey, string> =>
  Object.fromEntries(NUTRIENTS.map((n) => [n.key, '0'])) as Record<NutrientKey, string>

const form = reactive({
  kind: 'food' as FoodInput['kind'],
  name: '',
  brand: '',
  base_amount: '100',
  base_unit: 'g',
  nutrients: zero(),
  source: 'user',
  source_urls: [] as string[],
  looked_up_at: null as string | null,
  units: [] as { name: string; amount: string }[],
  ingredients: [] as IngRow[],
})
// 食材的食物資料（營養與單位），供單位下拉與即時計算
const ingFoods = reactive<Record<string, Food>>({})
const isRecipe = computed(() => form.kind === 'recipe')

const loaded = useResource(async () => {
  if (!props.id) return null
  const f = await getFood(props.id)
  Object.assign(form, {
    kind: f.kind,
    name: f.name,
    brand: f.brand,
    base_amount: f.base_amount,
    base_unit: f.base_unit,
    nutrients: { ...f.nutrients },
    source: f.source,
    source_urls: f.source_urls,
    looked_up_at: f.looked_up_at,
    units: f.units.map((u) => ({ ...u })),
    ingredients: f.ingredients.map((i) => ({ food_id: i.food_id, name: i.name, quantity: i.quantity, unit: i.unit })),
  })
  await Promise.all(
    f.ingredients.map(async (i) => {
      ingFoods[i.food_id] = await getFood(i.food_id)
    }),
  )
  return f
})
const ready = computed(() => !props.id || !!loaded.data.value)

function unitOptions(foodId: string): string[] {
  const f = ingFoods[foodId]
  return f ? [f.base_unit, ...f.units.map((u) => u.name)] : []
}

// 料理營養 = 食材加總（與後端相同：換算成食材基準單位後依基準份量比例）
const computed9 = computed(() => {
  const out = Object.fromEntries(NUTRIENTS.map((n) => [n.key, 0])) as Record<NutrientKey, number>
  for (const i of form.ingredients) {
    const f = ingFoods[i.food_id]
    if (!f) continue
    const q = Number(i.quantity)
    const per = i.unit === f.base_unit ? 1 : Number(f.units.find((u) => u.name === i.unit)?.amount)
    const base = Number(f.base_amount)
    if (!Number.isFinite(q) || !Number.isFinite(per) || !base) continue
    for (const n of NUTRIENTS) out[n.key] += (Number(f.nutrients[n.key]) * q * per) / base
  }
  return out
})

function addUnit() {
  form.units.push({ name: '', amount: '' })
}

// 加食材與替換共用食品選擇面板，同時只開一個
const panel = ref<'none' | 'add' | { replace: number }>('none')
const replacingAt = computed(() => (typeof panel.value === 'object' ? panel.value.replace : -1))
const exclude = computed(() => (props.id ? [props.id] : []))

// 關閉面板後聚焦（data-focus）：add 為「＋ 加一項」、replace:位置 為替換鈕、qty:位置 為數量框
const ingSection = ref<HTMLElement | null>(null)
function focusAfterClose(target: string) {
  void nextTick(() => {
    const el = ingSection.value?.querySelector<HTMLElement>(`[data-focus="${target}"]`)
    el?.focus()
    if (el instanceof HTMLInputElement) el.select()
  })
}

function closePanel() {
  const at = replacingAt.value
  panel.value = 'none'
  focusAfterClose(at >= 0 ? `replace:${at}` : 'add')
}

function addIngredient(f: Food) {
  ingFoods[f.id] = f
  form.ingredients.push({ food_id: f.id, name: f.name, quantity: '1', unit: f.base_unit })
  closePanel()
}

function openReplace(idx: number) {
  panel.value = replacingAt.value === idx ? 'none' : { replace: idx }
}

// 換成食品 f：原單位在 f 可用時保留數量與單位，否則改為 1 個基準單位並標示待確認（聚焦、全選數量）
function replaceIngredient(idx: number, f: Food) {
  const row = form.ingredients[idx]
  if (!row) return
  ingFoods[f.id] = f
  const amount = replacementAmount(f, row.quantity.trim(), row.unit, { quantity: '1', unit: f.base_unit })
  form.ingredients[idx] = { food_id: f.id, name: f.name, quantity: amount.quantity, unit: amount.unit, review: amount.needsReview }
  panel.value = 'none'
  focusAfterClose(amount.needsReview ? `qty:${idx}` : `replace:${idx}`)
}
function removeIngredient(i: number) {
  form.ingredients.splice(i, 1)
  if (replacingAt.value >= 0) panel.value = 'none'
}

const fe = useFormErrors(['kind', 'name', 'brand', 'base_amount', 'base_unit', 'units', 'ingredients'])

async function submit() {
  const nutrients = isRecipe.value
    ? zero()
    : (Object.fromEntries(NUTRIENTS.map((n) => [n.key, form.nutrients[n.key].trim() || '0'])) as Record<NutrientKey, string>)
  const input: FoodInput = {
    kind: form.kind,
    name: form.name.trim(),
    brand: form.brand.trim(),
    base_amount: form.base_amount.trim(),
    base_unit: form.base_unit.trim(),
    nutrients,
    source: form.source,
    source_urls: form.source_urls,
    looked_up_at: form.looked_up_at,
    units: form.units.map((u) => ({ name: u.name.trim(), amount: u.amount.trim() })),
  }
  if (isRecipe.value) {
    input.ingredients = form.ingredients.map((i) => ({ food_id: i.food_id, quantity: i.quantity.trim(), unit: i.unit }))
  }
  const ok = await fe.run(() => saveFood(props.id ?? null, input))
  if (!ok) return
  // 修改既有食品：有紀錄使用時詢問是否套用到過去紀錄，處理完才返回
  if (props.id) await requestReapply([props.id])
  await back()
}

const confirmArchive = ref(false)
async function archive() {
  if (!props.id) return
  const id = props.id
  const ok = await fe.run(() => archiveFood(id))
  confirmArchive.value = false
  if (ok) await back()
}
const confirmDelete = ref(false)
// 刪除常因食物仍被使用而失敗，原因顯示在確認視窗內（表單頂端可能不在畫面上）
const deleteError = ref('')
function openDelete() {
  deleteError.value = ''
  confirmDelete.value = true
}
async function remove() {
  if (!props.id) return
  const id = props.id
  if (await fe.run(() => deleteFood(id))) {
    confirmDelete.value = false
    await back()
  } else {
    deleteError.value = fe.general.value
  }
}

const isArchived = computed(() => loaded.data.value?.status === 'archived')
async function unarchive() {
  if (!props.id) return
  const id = props.id
  if (await fe.run(() => unarchiveFood(id))) await back()
}
</script>

<template>
  <div class="st-page">
    <p v-if="loaded.error.value" class="st-err" role="alert">
      {{ loaded.error.value.message }}
      <button type="button" class="st-link" @click="loaded.reload()">重試</button>
    </p>
    <p v-else-if="!ready" class="st-muted">載入中…</p>
    <form v-else class="st-form" novalidate @submit.prevent="submit">
      <p v-if="fe.general.value" class="st-err" role="alert">{{ fe.general.value }}</p>

      <FormField label="種類" :error="fe.errors.kind">
        <select v-model="form.kind">
          <option v-for="k in FOOD_KINDS" :key="k.key" :value="k.key">{{ k.label }}</option>
        </select>
      </FormField>
      <FormField label="名稱" :error="fe.errors.name"><input v-model="form.name" type="text" /></FormField>
      <FormField label="品牌" :error="fe.errors.brand"><input v-model="form.brand" type="text" /></FormField>
      <div class="fe-pair">
        <FormField label="基準量" :error="fe.errors.base_amount">
          <input v-model="form.base_amount" type="text" inputmode="decimal" />
        </FormField>
        <FormField label="基準單位" :error="fe.errors.base_unit"><input v-model="form.base_unit" type="text" /></FormField>
      </div>
      <p v-if="isArchived" class="st-muted" data-testid="archived-badge">已封存</p>
      <p v-if="props.id" class="st-sub">{{ SOURCE_LABEL[form.source] ?? form.source }}</p>

      <section class="st-section" aria-label="營養素">
        <h2 class="fe-title">營養素（每 {{ form.base_amount }} {{ form.base_unit }}）</h2>
        <div v-for="n in NUTRIENTS" :key="n.key" class="fe-nut">
          <template v-if="isRecipe">
            <span>{{ n.label }}</span>
            <span :data-testid="`nutrient-${n.key}`">{{ formatNutrient(String(computed9[n.key])) }} {{ n.unit }}</span>
          </template>
          <label v-else class="fe-nut-in">
            <span>{{ n.label }}（{{ n.unit }}）</span>
            <input v-model="form.nutrients[n.key]" type="text" inputmode="decimal" :aria-label="n.label" />
          </label>
        </div>
      </section>

      <section class="st-section" aria-label="換算單位">
        <h2 class="fe-title">換算單位</h2>
        <p v-if="fe.errors.units" class="st-err" role="alert">{{ fe.errors.units }}</p>
        <div v-for="(u, i) in form.units" :key="i" class="fe-line">
          <input v-model="u.name" type="text" placeholder="單位名稱" :aria-label="`換算單位 ${i + 1} 名稱`" />
          <span>＝</span>
          <input v-model="u.amount" type="text" inputmode="decimal" :aria-label="`換算單位 ${i + 1} 數量`" />
          <span>{{ form.base_unit }}</span>
          <button type="button" class="st-link danger" @click="form.units.splice(i, 1)">移除</button>
        </div>
        <Button type="button" variant="secondary" @click="addUnit">新增單位</Button>
      </section>

      <section v-if="isRecipe" ref="ingSection" class="st-section" aria-label="食材">
        <h2 class="fe-title">食材</h2>
        <p v-if="fe.errors.ingredients" class="st-err" role="alert">{{ fe.errors.ingredients }}</p>
        <div class="fe-ings">
          <template v-for="(i, idx) in form.ingredients" :key="i.food_id + idx">
            <div class="fe-line">
              <span class="fe-ing-name">{{ i.name }}</span>
              <input
                v-model="i.quantity"
                type="text"
                inputmode="decimal"
                data-testid="ing-qty"
                :data-focus="`qty:${idx}`"
                :aria-label="`${i.name} 數量`"
                :data-review="i.review || undefined"
                @input="i.review = false"
              />
              <select v-model="i.unit" data-testid="ing-unit" :aria-label="`${i.name} 單位`" @change="i.review = false">
                <option v-for="u in unitOptions(i.food_id)" :key="u" :value="u">{{ u }}</option>
              </select>
              <button
                type="button"
                class="fe-replace"
                data-testid="ing-replace"
                :data-focus="`replace:${idx}`"
                :disabled="fe.busy.value"
                :aria-label="`替換 ${i.name}`"
                :aria-expanded="replacingAt === idx"
                @click="openReplace(idx)"
              >
                ⇄
              </button>
              <button type="button" class="st-link danger" @click="removeIngredient(idx)">移除</button>
            </div>
            <FoodPicker
              v-if="replacingAt === idx"
              :page-size="8"
              :label="`替換 ${i.name}`"
              :exclude="exclude"
              :disabled="fe.busy.value"
              @pick="replaceIngredient(idx, $event)"
              @cancel="closePanel"
            />
          </template>
        </div>
        <FoodPicker
          v-if="panel === 'add'"
          :page-size="8"
          label="加食材"
          :exclude="exclude"
          :disabled="fe.busy.value"
          @pick="addIngredient"
          @cancel="closePanel"
        />
        <button v-else type="button" class="fe-add" data-testid="ing-add" data-focus="add" :disabled="fe.busy.value" @click="panel = 'add'">＋ 加一項</button>
      </section>

      <Button type="submit" variant="primary" block :disabled="fe.busy.value">儲存</Button>
      <Button v-if="isArchived" type="button" variant="secondary" block :disabled="fe.busy.value" @click="unarchive">解除封存</Button>
      <Button v-else-if="props.id" type="button" variant="secondary" block :disabled="fe.busy.value" data-testid="archive-open" @click="confirmArchive = true">封存</Button>
      <Button v-if="props.id" type="button" variant="danger" block :disabled="fe.busy.value" @click="openDelete">刪除</Button>
    </form>

    <Sheet v-model="confirmDelete" title="刪除食物">
      <p class="fe-ask">確定要刪除「{{ loaded.data.value?.name ?? form.name }}」？</p>
      <p v-if="deleteError" class="st-err" role="alert" data-testid="delete-error">{{ deleteError }}</p>
      <div class="fe-ask-actions">
        <Button type="button" variant="secondary" @click="confirmDelete = false">取消</Button>
        <Button type="button" variant="danger" :disabled="fe.busy.value" @click="remove">確認刪除</Button>
      </div>
    </Sheet>

    <Sheet v-model="confirmArchive" title="封存食物">
      <p class="fe-ask">確定要封存「{{ loaded.data.value?.name ?? form.name }}」？</p>
      <div class="fe-ask-actions">
        <Button type="button" variant="secondary" @click="confirmArchive = false">取消</Button>
        <Button type="button" variant="primary" :disabled="fe.busy.value" data-testid="archive-confirm" @click="archive">確認封存</Button>
      </div>
    </Sheet>
  </div>
</template>

<style scoped>
.fe-pair,
.fe-line {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.fe-pair > * {
  flex: 1;
  min-width: 120px;
}
.fe-title {
  font-size: var(--fs-body);
  font-weight: 700;
}
.fe-nut {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}
.fe-nut-in {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  width: 100%;
}
.fe-nut-in input {
  width: 6.7em;
}
.fe-line input,
.fe-line select,
.fe-nut-in input,
.st-form select,
.st-form input[type='text'],
.st-form input[type='search'] {
  min-height: var(--tap);
  padding: 0 10px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-card-sm);
  background: var(--bg);
  color: var(--text);
  font: inherit;
  min-width: 0;
}
.fe-line input {
  width: 5.4em;
}
.fe-ing-name {
  flex: 1;
  min-width: 100px;
}
.fe-ings {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.fe-line input[data-review='true'] {
  border-color: var(--warn-text);
  background: var(--warn-bg);
}
.fe-replace {
  width: var(--tap);
  height: var(--tap);
  border: 0;
  background: none;
  color: var(--text-muted);
  font: inherit;
  cursor: pointer;
}
.fe-replace:disabled,
.fe-add:disabled {
  color: var(--text-muted);
  cursor: default;
}
.fe-add {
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
.fe-ask {
  margin: 0 0 16px;
  line-height: 1.6;
}
.fe-ask-actions {
  display: flex;
  gap: 8px;
}
.fe-ask-actions > * {
  flex: 1;
}
</style>
