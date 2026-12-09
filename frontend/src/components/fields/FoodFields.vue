<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { ApiError } from '../../lib/api'
import { NUTRIENTS, formatNutrient, getFood, replacementAmount, type Food, type NutrientKey } from '../../lib/diet'
import { cachedFood } from '../../lib/foodCache'
import { FOOD_KINDS } from '../../lib/foodLabels'
import type { FoodFormValue, FoodIngRow } from '../../lib/foodForm'
import { catalogCtx } from '../../lib/items/ctx'
import { foodDetailFields, foodNameField } from '../../lib/items/diet'
import { recipeTotals, type IngredientSource } from '../../lib/recipeTotals'
import FoodPicker from '../FoodPicker.vue'
import ItemField from '../ItemField.vue'
import Button from '../Button.vue'
import { useOriginal } from './useFieldModel'

// 食品的受控欄位區：種類、名稱、品牌、基準量、營養素（組合為食材加總）、換算單位與食材。
// 不保存表單值，每次輸入都送出新物件；食材的食品內容（單位、營養）在這裡讀取。
// 食材讀取中或讀取失敗時送出 blocked，外框據此停用儲存
const props = defineProps<{
  modelValue: FoodFormValue
  errors?: Record<string, string>
  disabled?: boolean
  // 選食材時排除的食品（例如修改中的食品本身）
  exclude?: string[]
  // 同草稿新增的食品，鍵為 'ref:<代稱>'
  draftFoods?: Record<string, IngredientSource & { name: string }>
  // 讀不到食品（404）時的名稱
  nameOf?: (foodId: string) => string
  // 原值（比較基準）：與原值不同的欄位黃底並可還原
  original?: Partial<FoodFormValue>
}>()
const emit = defineEmits<{ 'update:modelValue': [FoodFormValue]; blocked: [boolean] }>()

const v = computed(() => props.modelValue)
const isRecipe = computed(() => v.value.kind === 'recipe')
const err = (k: string) => props.errors?.[k]
// 營養素錯誤（鍵為 nutrients.<營養素>）：食品顯示在該欄下方；組合沒有營養素欄位，改顯示在上方
const nutrientTopErrors = computed(() =>
  isRecipe.value ? NUTRIENTS.map((n) => err(`nutrients.${n.key}`)).filter((m): m is string => !!m) : [],
)
const val = (e: Event) => (e.target as HTMLInputElement).value

// 最後送出的值（以內容比較）：父層可能每次傳回內容相同的新物件（例如設定變更由 op.food 重新組出），不依物件身分判斷
let lastEmitted = ''
function update(next: FoodFormValue) {
  lastEmitted = JSON.stringify(next)
  emit('update:modelValue', next)
}
function set(patch: Partial<FoodFormValue>) {
  update({ ...v.value, ...patch })
}
function setNutrient(key: NutrientKey, x: string) {
  set({ nutrients: { ...v.value.nutrients, [key]: x } })
}
function setUnit(i: number, patch: Partial<FoodFormValue['units'][number]>) {
  set({ units: v.value.units.map((u, j) => (j === i ? { ...u, ...patch } : u)) })
}
function setIng(i: number, patch: Partial<FoodIngRow>) {
  set({ ingredients: v.value.ingredients.map((r, j) => (j === i ? { ...r, ...patch } : r)) })
}

const isRef = (id: string) => id.startsWith('ref:')
const draftOf = (id: string) => (isRef(id) ? props.draftFoods?.[id] : undefined)

// 資料庫食材（營養與單位），供單位下拉與即時計算
const ingFoods = reactive<Record<string, Food>>({})
const missing = reactive(new Set<string>()) // 404：食材已刪除
const failed = reactive(new Set<string>()) // 暫時性錯誤，可重試
const inflight = new Set<string>()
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
      inflight.add(id)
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
        inflight.delete(id)
        pending.value--
      }
    }),
  )
}
// 值中出現尚未讀取的食材（開啟時、還原或外部換了值）就讀取；讀取失敗的等使用者按重試
watch(
  () => dbIds(v.value.ingredients),
  (ids) => {
    const todo = ids.filter((id) => !ingFoods[id] && !missing.has(id) && !failed.has(id) && !inflight.has(id))
    if (todo.length) void load(todo)
  },
  { immediate: true },
)

// 目前仍被引用的資料庫食材（食材列與同草稿料理遞迴引用）；不是料理時沒有食材
const usedIds = computed(() => new Set(isRecipe.value ? dbIds(v.value.ingredients) : []))
const usedFailed = computed(() => [...failed].filter((id) => usedIds.value.has(id)))
const retry = () => load(usedFailed.value)

const loading = computed(() => pending.value > 0)
const rowMissing = (id: string) => missing.has(id) && !ingFoods[id]
const blocked = computed(
  () =>
    loading.value ||
    usedFailed.value.length > 0 ||
    (isRecipe.value && v.value.ingredients.some((i) => rowMissing(i.food_id))),
)
watch(blocked, (b) => emit('blocked', b), { immediate: true })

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
const totals = computed(() => recipeTotals(v.value.ingredients, lookup))

// 加食材與替換共用食品選擇面板，同時只開一個
const panel = ref<'none' | 'add' | { replace: number }>('none')
const replacingAt = computed(() => (typeof panel.value === 'object' ? panel.value.replace : -1))
const excludeIds = computed(() => props.exclude ?? [])
// 外部換了值（例如彈窗切換項目）時，開著的選擇面板屬於前一個值，一併關閉；自己送出的值傳回時不算
watch(
  () => props.modelValue,
  (x) => {
    if (JSON.stringify(x) !== lastEmitted) panel.value = 'none'
  },
)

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
  set({ ingredients: [...v.value.ingredients, { food_id: f.id, quantity: '1', unit: f.base_unit }] })
  closePanel()
}

function openReplace(idx: number) {
  panel.value = replacingAt.value === idx ? 'none' : { replace: idx }
}

// 換成食品 f：原單位在 f 可用時保留數量與單位，否則改為 1 個基準單位並標示待確認（聚焦、全選數量）
function replaceIngredient(idx: number, f: Food) {
  const row = v.value.ingredients[idx]
  if (!row) return
  remember(f)
  const amount = replacementAmount(f, row.quantity.trim(), row.unit, { quantity: '1', unit: f.base_unit })
  set({
    ingredients: v.value.ingredients.map((r, j) =>
      j === idx ? { food_id: f.id, quantity: amount.quantity, unit: amount.unit, review: amount.needsReview } : r,
    ),
  })
  panel.value = 'none'
  focusAfterClose(amount.needsReview ? `qty:${idx}` : `replace:${idx}`)
}
function removeIngredient(i: number) {
  set({ ingredients: v.value.ingredients.filter((_, j) => j !== i) })
  if (replacingAt.value >= 0) panel.value = 'none'
}

// 原值比對：以食品的欄位文字比較（基準量的文字含單位，數量與單位各自只換自己的值比較）；
// 食材名稱取已讀到的食材、同草稿新食品或名稱對照
const FIELDS = [foodNameField<FoodFormValue>((x) => x), ...foodDetailFields<FoodFormValue>((x) => x)]
const ctx = computed(() =>
  catalogCtx(
    {},
    {
      food: (id) => {
        const d = draftOf(id)
        if (d) return { name: d.name } as Food
        if (ingFoods[id]) return ingFoods[id]
        if (missing.has(id)) return props.nameOf ? ({ name: props.nameOf(id) } as Food) : null
        return cachedFood(id)
      },
    },
  ),
)
const { mark, restore, patchOf, patchAt } = useOriginal({
  value: () => v.value,
  original: () => props.original,
  set,
  def: () => ({ fields: FIELDS }),
  ctx: () => ctx.value,
})
function restoreIngredients() {
  restore('ingredients')
  panel.value = 'none'
}
// 顯示在欄位下的錯誤鍵（依目前顯示的欄位）：其餘錯誤由彈窗顯示在表單上方
// 組合的營養素錯誤顯示在上方的錯誤列，也算已顯示
defineExpose({
  errorKeys: computed(() => ['kind', 'name', 'brand', 'base_amount', 'base_unit', 'units', ...NUTRIENTS.map((n) => `nutrients.${n.key}`), ...(isRecipe.value ? ['ingredients'] : [])]),
})
</script>

<template>
  <div class="ff-food">
    <p v-for="(m, i) in nutrientTopErrors" :key="i" class="st-err" role="alert">{{ m }}</p>
    <p v-if="loadError && usedFailed.length" class="st-err" role="alert">
      {{ loadError }}
      <button type="button" class="st-link" :disabled="loading" @click="retry">重試</button>
    </p>
    <p v-if="loading" class="st-muted">載入中…</p>

    <ItemField label="種類" :error="err('kind')" :original="mark('kind')" :disabled="disabled" @restore="restore('kind')">
      <select :value="v.kind" name="kind" :disabled="disabled" @change="set({ kind: val($event) as FoodFormValue['kind'] })">
        <option v-for="k in FOOD_KINDS" :key="k.key" :value="k.key">{{ k.label }}</option>
      </select>
    </ItemField>
    <ItemField label="名稱" :error="err('name')" :original="mark('name')" :disabled="disabled" @restore="restore('name')">
      <input :value="v.name" type="text" name="name" :disabled="disabled" @input="set({ name: val($event) })" />
    </ItemField>
    <ItemField label="品牌" :error="err('brand')" :original="mark('brand')" :disabled="disabled" @restore="restore('brand')">
      <input :value="v.brand" type="text" name="brand" :disabled="disabled" @input="set({ brand: val($event) })" />
    </ItemField>
    <div class="fe-pair">
      <ItemField
        label="基準量"
        :error="err('base_amount')"
        :original="mark('base', patchOf('base_amount'))"
        :disabled="disabled"
        @restore="restore('base', patchOf('base_amount'))"
      >
        <input :value="v.base_amount" type="text" inputmode="decimal" name="base_amount" :disabled="disabled" @input="set({ base_amount: val($event) })" />
      </ItemField>
      <ItemField
        label="基準單位"
        :error="err('base_unit')"
        :original="mark('base', patchOf('base_unit'))"
        :disabled="disabled"
        @restore="restore('base', patchOf('base_unit'))"
      >
        <input :value="v.base_unit" type="text" name="base_unit" :disabled="disabled" @input="set({ base_unit: val($event) })" />
      </ItemField>
    </div>
    <slot name="meta" />

    <section class="st-section" aria-label="營養素">
      <h2 class="fe-title">營養素（每 {{ v.base_amount }} {{ v.base_unit }}）</h2>
      <template v-if="isRecipe">
        <div v-for="n in NUTRIENTS" :key="n.key" class="fe-nut">
          <span>{{ n.label }}</span>
          <span :data-testid="`nutrient-${n.key}`">{{ formatNutrient(String(totals[n.key])) }} {{ n.unit }}</span>
        </div>
      </template>
      <template v-else>
        <ItemField
          v-for="n in NUTRIENTS"
          :key="n.key"
          class="fe-nut"
          :label="`${n.label}（${n.unit}）`"
          :error="err(`nutrients.${n.key}`)"
          :original="mark(n.key, patchAt('nutrients', n.key))"
          :disabled="disabled"
          @restore="restore(n.key, patchAt('nutrients', n.key))"
        >
          <input
            :value="v.nutrients[n.key]"
            type="text"
            inputmode="decimal"
            :aria-label="n.label"
            :disabled="disabled"
            @input="setNutrient(n.key, val($event))"
          />
        </ItemField>
      </template>
    </section>

    <ItemField
      group
      class="st-section fe-group"
      label="換算單位"
      :error="err('units')"
      :original="mark('units')"
      :disabled="disabled"
      @restore="restore('units')"
    >
      <div v-for="(u, i) in v.units" :key="i" class="fe-line">
        <input
          :value="u.name"
          type="text"
          placeholder="單位名稱"
          :aria-label="`換算單位 ${i + 1} 名稱`"
          :disabled="disabled"
          @input="setUnit(i, { name: val($event) })"
        />
        <span>＝</span>
        <input
          :value="u.amount"
          type="text"
          inputmode="decimal"
          :aria-label="`換算單位 ${i + 1} 數量`"
          :disabled="disabled"
          @input="setUnit(i, { amount: val($event) })"
        />
        <span>{{ v.base_unit }}</span>
        <button type="button" class="st-link danger" :disabled="disabled" @click="set({ units: v.units.filter((_, j) => j !== i) })">移除</button>
      </div>
      <Button type="button" variant="secondary" :disabled="disabled" @click="set({ units: [...v.units, { name: '', amount: '' }] })">新增單位</Button>
    </ItemField>

    <div v-if="isRecipe" ref="ingSection">
      <ItemField
        group
        class="st-section fe-group"
        label="食材"
        :error="err('ingredients')"
        :original="mark('ingredients')"
        :disabled="disabled"
        @restore="restoreIngredients"
      >
        <div class="fe-ings">
          <template v-for="(i, idx) in v.ingredients" :key="i.food_id + idx">
            <div class="fe-line">
              <span class="fe-ing-name">{{ rowName(i.food_id) }}</span>
              <template v-if="rowMissing(i.food_id)">
                <span class="st-muted">無法讀取</span>
              </template>
              <template v-else>
                <input
                  :value="i.quantity"
                  type="text"
                  inputmode="decimal"
                  data-testid="ing-qty"
                  :data-focus="`qty:${idx}`"
                  :aria-label="`${rowName(i.food_id)} 數量`"
                  :data-review="i.review || undefined"
                  :disabled="disabled"
                  @input="setIng(idx, { quantity: val($event), review: false })"
                />
                <select
                  :value="i.unit"
                  data-testid="ing-unit"
                  :aria-label="`${rowName(i.food_id)} 單位`"
                  :disabled="disabled"
                  @change="setIng(idx, { unit: val($event), review: false })"
                >
                  <option v-for="u in unitOptions(i.food_id)" :key="u" :value="u">{{ u }}</option>
                </select>
                <button
                  v-if="!isRef(i.food_id)"
                  type="button"
                  class="fe-replace"
                  data-testid="ing-replace"
                  :data-focus="`replace:${idx}`"
                  :disabled="disabled"
                  :aria-label="`替換 ${rowName(i.food_id)}`"
                  :aria-expanded="replacingAt === idx"
                  @click="openReplace(idx)"
                >
                  ⇄
                </button>
              </template>
              <button type="button" class="st-link danger" :disabled="disabled" @click="removeIngredient(idx)">移除</button>
            </div>
            <FoodPicker
              v-if="replacingAt === idx"
              :page-size="8"
              :label="`替換 ${rowName(i.food_id)}`"
              :exclude="excludeIds"
              :disabled="disabled"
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
          :disabled="disabled"
          @pick="addIngredient"
          @cancel="closePanel"
        />
        <button v-else type="button" class="fe-add" data-testid="ing-add" data-focus="add" :disabled="disabled" @click="panel = 'add'">＋ 加一項</button>
      </ItemField>
    </div>
  </div>
</template>

<style scoped>
.ff-food {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.fe-group :deep(.lab) {
  gap: 8px;
}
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
.fe-title,
.fe-group :deep(legend.lbl) {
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
/* 營養素：標籤與輸入欄同一行，錯誤靠右 */
.fe-nut :deep(label.lab) {
  flex-direction: row;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  width: 100%;
}
.fe-nut :deep(.lbl) {
  font-size: inherit;
  font-weight: inherit;
}
.fe-nut :deep(label.lab input) {
  width: 8rem;
}
.fe-nut :deep(.err) {
  width: 100%;
  text-align: right;
}
.fe-line input,
.fe-line select,
.fe-nut input,
.ff-food select,
.ff-food input[type='text'],
.ff-food input[type='search'] {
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
