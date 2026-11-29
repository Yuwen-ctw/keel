<script setup lang="ts">
import { computed, nextTick, reactive, ref } from 'vue'
import { ApiError } from '../lib/api'
import { NUTRIENTS, formatNutrient, getFood, replacementAmount, type Food, type FoodInput, type NutrientKey } from '../lib/diet'
import { recipeTotals, type IngredientSource } from '../lib/recipeTotals'
import Button from './Button.vue'
import FoodPicker from './FoodPicker.vue'
import FormField from './FormField.vue'
import { FOOD_KINDS } from '../lib/foodLabels'

const props = defineProps<{
  initial: FoodInput
  exclude?: string[]
  busy?: boolean
  errors?: Record<string, string>
  general?: string
  // 同草稿新增的食品，鍵為 'ref:<代稱>'
  draftFoods?: Record<string, IngredientSource & { name: string }>
  // 讀不到食品（404）時的名稱
  nameOf?: (foodId: string) => string
  // 隱藏「儲存」（例如 actions 顯示確認列時）
  hideSubmit?: boolean
}>()
const emit = defineEmits<{ submit: [input: FoodInput] }>()

interface IngRow {
  food_id: string
  quantity: string
  unit: string
  review?: boolean // 替換後用量待確認，修改數量或單位後解除；不送出
}

const zero = (): Record<NutrientKey, string> =>
  Object.fromEntries(NUTRIENTS.map((n) => [n.key, '0'])) as Record<NutrientKey, string>

const init = props.initial
const form = reactive({
  kind: init.kind,
  name: init.name,
  brand: init.brand,
  base_amount: init.base_amount,
  base_unit: init.base_unit,
  nutrients: { ...zero(), ...init.nutrients },
  units: init.units.map((u) => ({ ...u })),
  ingredients: (init.ingredients ?? []).map((i): IngRow => ({ ...i })),
})
const isRecipe = computed(() => form.kind === 'recipe')
const err = (k: string) => props.errors?.[k]
// 營養素錯誤（鍵為 nutrients.<營養素>）：食品顯示在該欄下方；組合沒有營養素欄位，改顯示在上方
const nutrientTopErrors = computed(() =>
  isRecipe.value ? NUTRIENTS.map((n) => err(`nutrients.${n.key}`)).filter((m): m is string => !!m) : [],
)

const isRef = (id: string) => id.startsWith('ref:')
const draftOf = (id: string) => (isRef(id) ? props.draftFoods?.[id] : undefined)

// 資料庫食材（營養與單位），供單位下拉與即時計算
const ingFoods = reactive<Record<string, Food>>({})
const missing = reactive(new Set<string>()) // 404：食材已刪除
const failed = reactive(new Set<string>()) // 暫時性錯誤，可重試
const pending = ref(0)
const loadError = ref('')

// 要讀取的資料庫食材：食材列本身，以及同草稿料理（遞迴）引用的資料庫食材
function dbIds(lines: { food_id: string }[], seen = new Set<string>()): string[] {
  const out: string[] = []
  for (const l of lines) {
    if (seen.has(l.food_id)) continue
    seen.add(l.food_id)
    if (isRef(l.food_id)) out.push(...dbIds(draftOf(l.food_id)?.ingredients ?? [], seen))
    else out.push(l.food_id)
  }
  return out
}

async function load(ids: string[]) {
  loadError.value = ''
  pending.value += ids.length
  await Promise.all(
    ids.map(async (id) => {
      try {
        ingFoods[id] = await getFood(id)
        failed.delete(id)
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) {
          missing.add(id)
          failed.delete(id)
        } else {
          failed.add(id)
          loadError.value = e instanceof Error ? e.message : '發生錯誤，請稍後再試'
        }
      } finally {
        pending.value--
      }
    }),
  )
}
// initial 與 draftFoods 只在掛載時讀一次；呼叫端要重設表單請以 :key 重新掛載
void load(dbIds(form.ingredients))

// 目前仍被引用的資料庫食材（食材列與同草稿料理遞迴引用）；不是料理時沒有食材
const usedIds = computed(() => new Set(isRecipe.value ? dbIds(form.ingredients) : []))
const usedFailed = computed(() => [...failed].filter((id) => usedIds.value.has(id)))
const retry = () => load(usedFailed.value)

const loading = computed(() => pending.value > 0)
const rowMissing = (id: string) => missing.has(id) && !ingFoods[id]
const blocked = computed(
  () =>
    loading.value ||
    usedFailed.value.length > 0 ||
    (isRecipe.value && form.ingredients.some((i) => rowMissing(i.food_id))),
)

// 由選擇面板取得食品資料：之前讀取失敗或 404 的紀錄一併清除
function remember(f: Food) {
  ingFoods[f.id] = f
  failed.delete(f.id)
  missing.delete(f.id)
}

function rowName(id: string): string {
  return draftOf(id)?.name ?? ingFoods[id]?.name ?? props.nameOf?.(id) ?? ''
}
function unitOptions(id: string): string[] {
  const f = draftOf(id) ?? ingFoods[id]
  return f ? [f.base_unit, ...f.units.map((u) => u.name)] : []
}

// 料理營養 = 食材加總；資料庫食品用後端算好的營養，同草稿料理遞迴展開其食材
function lookup(id: string): IngredientSource | undefined {
  const d = draftOf(id)
  if (d) return d
  const f = ingFoods[id]
  return f ? { ...f, ingredients: undefined } : undefined
}
const totals = computed(() => recipeTotals(form.ingredients, lookup))

function addUnit() {
  form.units.push({ name: '', amount: '' })
}

// 加食材與替換共用食品選擇面板，同時只開一個
const panel = ref<'none' | 'add' | { replace: number }>('none')
const replacingAt = computed(() => (typeof panel.value === 'object' ? panel.value.replace : -1))
const excludeIds = computed(() => props.exclude ?? [])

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
  remember(f)
  form.ingredients.push({ food_id: f.id, quantity: '1', unit: f.base_unit })
  closePanel()
}

function openReplace(idx: number) {
  panel.value = replacingAt.value === idx ? 'none' : { replace: idx }
}

// 換成食品 f：原單位在 f 可用時保留數量與單位，否則改為 1 個基準單位並標示待確認（聚焦、全選數量）
function replaceIngredient(idx: number, f: Food) {
  const row = form.ingredients[idx]
  if (!row) return
  remember(f)
  const amount = replacementAmount(f, row.quantity.trim(), row.unit, { quantity: '1', unit: f.base_unit })
  form.ingredients[idx] = { food_id: f.id, quantity: amount.quantity, unit: amount.unit, review: amount.needsReview }
  panel.value = 'none'
  focusAfterClose(amount.needsReview ? `qty:${idx}` : `replace:${idx}`)
}
function removeIngredient(i: number) {
  form.ingredients.splice(i, 1)
  if (replacingAt.value >= 0) panel.value = 'none'
}

function submit() {
  if (props.busy || blocked.value) return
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
    source: init.source,
    source_urls: init.source_urls,
    looked_up_at: init.looked_up_at,
    units: form.units.map((u) => ({ name: u.name.trim(), amount: u.amount.trim() })),
  }
  if (isRecipe.value) {
    input.ingredients = form.ingredients.map((i) => ({ food_id: i.food_id, quantity: i.quantity.trim(), unit: i.unit }))
  }
  emit('submit', input)
}
</script>

<template>
  <form class="st-form" novalidate @submit.prevent="submit">
    <p v-if="general" class="st-err" role="alert">{{ general }}</p>
    <p v-for="(m, i) in nutrientTopErrors" :key="i" class="st-err" role="alert">{{ m }}</p>
    <p v-if="loadError && usedFailed.length" class="st-err" role="alert">
      {{ loadError }}
      <button type="button" class="st-link" :disabled="loading" @click="retry">重試</button>
    </p>
    <p v-if="loading" class="st-muted">載入中…</p>

    <FormField label="種類" :error="err('kind')">
      <select v-model="form.kind">
        <option v-for="k in FOOD_KINDS" :key="k.key" :value="k.key">{{ k.label }}</option>
      </select>
    </FormField>
    <FormField label="名稱" :error="err('name')"><input v-model="form.name" type="text" /></FormField>
    <FormField label="品牌" :error="err('brand')"><input v-model="form.brand" type="text" /></FormField>
    <div class="fe-pair">
      <FormField label="基準量" :error="err('base_amount')">
        <input v-model="form.base_amount" type="text" inputmode="decimal" />
      </FormField>
      <FormField label="基準單位" :error="err('base_unit')"><input v-model="form.base_unit" type="text" /></FormField>
    </div>
    <slot name="meta" />

    <section class="st-section" aria-label="營養素">
      <h2 class="fe-title">營養素（每 {{ form.base_amount }} {{ form.base_unit }}）</h2>
      <div v-for="n in NUTRIENTS" :key="n.key" class="fe-nut">
        <template v-if="isRecipe">
          <span>{{ n.label }}</span>
          <span :data-testid="`nutrient-${n.key}`">{{ formatNutrient(String(totals[n.key])) }} {{ n.unit }}</span>
        </template>
        <label v-else class="fe-nut-in">
          <span>{{ n.label }}（{{ n.unit }}）</span>
          <input v-model="form.nutrients[n.key]" type="text" inputmode="decimal" :aria-label="n.label" />
        </label>
        <p v-if="!isRecipe && err(`nutrients.${n.key}`)" class="st-err fe-nut-err" role="alert">{{ err(`nutrients.${n.key}`) }}</p>
      </div>
    </section>

    <section class="st-section" aria-label="換算單位">
      <h2 class="fe-title">換算單位</h2>
      <p v-if="err('units')" class="st-err" role="alert">{{ err('units') }}</p>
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
      <p v-if="err('ingredients')" class="st-err" role="alert">{{ err('ingredients') }}</p>
      <div class="fe-ings">
        <template v-for="(i, idx) in form.ingredients" :key="i.food_id + idx">
          <div class="fe-line">
            <span class="fe-ing-name">{{ rowName(i.food_id) }}</span>
            <template v-if="rowMissing(i.food_id)">
              <span class="st-muted">無法讀取</span>
            </template>
            <template v-else>
              <input
                v-model="i.quantity"
                type="text"
                inputmode="decimal"
                data-testid="ing-qty"
                :data-focus="`qty:${idx}`"
                :aria-label="`${rowName(i.food_id)} 數量`"
                :data-review="i.review || undefined"
                @input="i.review = false"
              />
              <select v-model="i.unit" data-testid="ing-unit" :aria-label="`${rowName(i.food_id)} 單位`" @change="i.review = false">
                <option v-for="u in unitOptions(i.food_id)" :key="u" :value="u">{{ u }}</option>
              </select>
              <button
                v-if="!isRef(i.food_id)"
                type="button"
                class="fe-replace"
                data-testid="ing-replace"
                :data-focus="`replace:${idx}`"
                :disabled="busy"
                :aria-label="`替換 ${rowName(i.food_id)}`"
                :aria-expanded="replacingAt === idx"
                @click="openReplace(idx)"
              >
                ⇄
              </button>
            </template>
            <button type="button" class="st-link danger" @click="removeIngredient(idx)">移除</button>
          </div>
          <FoodPicker
            v-if="replacingAt === idx"
            :page-size="8"
            :label="`替換 ${rowName(i.food_id)}`"
            :exclude="excludeIds"
            :disabled="busy"
            @pick="replaceIngredient(idx, $event)"
            @cancel="closePanel"
          />
        </template>
      </div>
      <FoodPicker
        v-if="panel === 'add'"
        :page-size="8"
        label="加食材"
        :exclude="excludeIds"
        :disabled="busy"
        @pick="addIngredient"
        @cancel="closePanel"
      />
      <button v-else type="button" class="fe-add" data-testid="ing-add" data-focus="add" :disabled="busy" @click="panel = 'add'">＋ 加一項</button>
    </section>

    <Button v-if="!hideSubmit" type="submit" variant="primary" block :disabled="busy || blocked">儲存</Button>
    <slot name="actions" />
  </form>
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
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
}
.fe-nut-err {
  width: 100%;
  text-align: right;
}
.fe-nut-in {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  width: 100%;
}
.fe-nut-in input {
  width: 8rem;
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
  width: 6.4rem;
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
</style>
