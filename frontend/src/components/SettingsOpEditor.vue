<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ApiError } from '../lib/api'
import { useCatalog, type Category } from '../lib/catalog'
import { NATURES } from '../lib/categoryLabels'
import { NUTRIENTS, type Food, type FoodInput } from '../lib/diet'
import type { IngredientSource } from '../lib/recipeTotals'
import {
  categoryChoices,
  categoryCurrency,
  markEdited,
  routeError,
  sameFood,
  toFoodInput,
  type Choice,
} from '../lib/settingsEdit'
import { makeFoodNameOf, makeNameOf, type SettingsOp, type SettingsPayload } from '../lib/settingsOps'
import Button from './Button.vue'
import FoodForm from './FoodForm.vue'
import FoodPicker from './FoodPicker.vue'
import FormField from './FormField.vue'
import SettingsOpFooter from './SettingsOpFooter.vue'

const props = defineProps<{
  payload: SettingsPayload
  index: number
  busy: boolean
  error: ApiError | null
  // error 來自移除這一項的請求
  removed?: boolean
}>()
const emit = defineEmits<{ save: [op: SettingsOp]; remove: []; cancel: [] }>()

const KINDS = [
  { key: 'expense', label: '支出' },
  { key: 'income', label: '收入' },
  { key: 'budget', label: '預算' },
  { key: 'tag', label: '標籤' },
]
// 各操作的表單欄位（category_create 依目前顯示的欄位決定）；不在其中的錯誤欄位顯示在上方
const FIELDS: Record<string, string[]> = {
  category_rename: ['name'],
  category_merge: ['id', 'into'],
  category_archive: ['id'],
  budget_rule_create: ['expense_category_id', 'budget_id', 'effective_from'],
  nutrient_target_set: ['min', 'max'],
  food_archive: ['id'],
}

const orig = props.payload.ops[props.index]
const nameOf = computed(() => makeNameOf(props.payload))

const catalog = useCatalog()
const byKind = computed<Record<string, Category[]>>(() => ({
  expense: catalog.expense.data.value ?? [],
  income: catalog.income.data.value ?? [],
  budget: catalog.budget.data.value ?? [],
  tag: catalog.tag.data.value ?? [],
}))
const allCats = computed(() => KINDS.flatMap((k) => byKind.value[k.key]))
const choices = (opts: Parameters<typeof categoryChoices>[3]) =>
  categoryChoices(allCats.value, props.payload, props.index, opts)

// 目前值不在選項中（例如已封存）時補在最前面
function current(list: Choice[], value: string): Choice | null {
  return value && !list.some((c) => c.value === value) ? { value, label: nameOf.value(value) } : null
}
const withCurrent = (list: Choice[], value: string) => {
  const c = current(list, value)
  return c ? [c, ...list] : list
}

// 表單狀態
const kind = ref(orig.kind ?? 'expense')
const name = ref(orig.name ?? '')
const parent = ref(orig.parent_id ?? '')
const nature = ref(orig.nature ?? '')
const currency = ref(orig.currency ?? 'TWD')
const target = ref(orig.id ?? '')
const into = ref(orig.into ?? '')
const expense = ref(orig.expense_category_id ?? '')
const budget = ref(orig.budget_id ?? '')
const from = ref(orig.effective_from ?? '')
const min = ref(orig.min ?? '')
const max = ref(orig.max ?? '')
const foodName = ref(orig.op === 'food_archive' ? nameOf.value(orig.id) : '')
const picking = ref(false)
// 顯示移除確認列時，食品表單隱藏「儲存」
const confirmingRemove = ref(false)
const localErrors = ref<Record<string, string>>({})

// category_create
const showParent = computed(() => kind.value !== 'tag')
const showNature = computed(() => kind.value === 'expense')
const showCurrency = computed(() => kind.value === 'budget' && !parent.value)
const parentChoices = computed(() => withCurrent(choices({ kind: kind.value, topOnly: true }), parent.value))
function onKind() {
  parent.value = ''
  nature.value = ''
  currency.value = 'TWD'
}
function onParent() {
  if (parent.value) currency.value = 'TWD'
}

// 四種分類依種類分組（合併來源、封存目標）
const groups = computed(() => KINDS.map((k) => ({ label: k.label, items: choices({ kind: k.key }) })))
const targetExtra = computed(() => current(groups.value.flatMap((g) => g.items), target.value))

// 合併來源的種類：資料庫分類或同草稿新增的分類
function sourceKind(id: string): string | undefined {
  const c = allCats.value.find((x) => x.id === id)
  if (c) return c.kind
  if (!id.startsWith('ref:')) return undefined
  return props.payload.ops.find((o, j) => j < props.index && o.op === 'category_create' && o.ref === id.slice(4))?.kind
}
const mergeTargets = computed(() => {
  const k = sourceKind(target.value)
  if (!k) return []
  const cur = categoryCurrency(allCats.value, props.payload, target.value, props.index)
  return choices({ kind: k, currency: cur, excludeId: target.value })
})
const intoChoices = computed(() => withCurrent(mergeTargets.value, into.value))
function onSource() {
  if (!mergeTargets.value.some((c) => c.value === into.value)) into.value = ''
}

// budget_rule_create
const expenseChoices = computed(() => withCurrent(choices({ kind: 'expense' }), expense.value))
const budgetChoices = computed(() => withCurrent(choices({ kind: 'budget' }), budget.value))

// nutrient_target_set
const nutrient = NUTRIENTS.find((n) => n.key === orig.nutrient)

// food_archive
function pickFood(f: Food) {
  target.value = f.id
  foodName.value = f.name
  picking.value = false
}

// 錯誤；移除請求的錯誤（removed）項次依送出的陣列，換回原本編號且一律視為其他項
const routed = computed(() =>
  props.error ? routeError(props.error, props.index, props.payload, props.removed ? props.index : undefined) : null,
)
const visibleFields = computed(() => {
  if (orig.op !== 'category_create') return FIELDS[orig.op] ?? []
  const out = ['kind', 'name']
  if (showParent.value) out.push('parent_id')
  if (showNature.value) out.push('nature')
  if (showCurrency.value) out.push('currency')
  return out
})
const inForm = computed(() => !!routed.value?.field && visibleFields.value.includes(routed.value.field))

// 此操作需要的分類清單；讀取失敗時上方顯示錯誤與重試，並停用儲存
type CatKind = 'expense' | 'income' | 'budget' | 'tag'
const NEEDS: Record<string, CatKind[]> = {
  category_create: ['expense', 'income', 'budget', 'tag'],
  category_merge: ['expense', 'income', 'budget', 'tag'],
  category_archive: ['expense', 'income', 'budget', 'tag'],
  budget_rule_create: ['expense', 'budget'],
}
const failedLists = computed(() => (NEEDS[orig.op] ?? []).map((k) => catalog[k]).filter((r) => r.error.value))
const loadError = computed(() => failedLists.value[0]?.error.value?.message ?? '')
function retryLoad() {
  for (const r of failedLists.value) void r.reload()
}
const topError = computed(() => (routed.value && !inForm.value ? routed.value.message : ''))
const err = (f: string) => localErrors.value[f] || (inForm.value && routed.value?.field === f ? routed.value.message : '')

// food_create、food_update：以 FoodForm 編輯該項提出的 food
const isFood = orig.op === 'food_create' || orig.op === 'food_update'
const foodInitial: FoodInput | null = isFood ? toFoodInput(orig.food ?? {}) : null
const foodExclude = orig.op === 'food_update' && orig.id ? [orig.id] : []
const foodNameOf = makeFoodNameOf(props.payload)
// 同草稿較前面新增的食品，供料理食材以 ref:<代稱> 引用
const draftFoods: Record<string, IngredientSource & { name: string }> = {}
props.payload.ops.forEach((o, j) => {
  if (j < props.index && o.op === 'food_create' && o.ref && o.food)
    draftFoods[`ref:${o.ref}`] = { ...toFoodInput(o.food), name: o.food.name ?? '' }
})
function submitFood(input: FoodInput) {
  if (props.busy || !foodInitial) return
  if (sameFood(foodInitial, input)) emit('cancel')
  else emit('save', markEdited(orig, input))
}
// FoodForm 上的欄位；units[0].name、ingredients[1].quantity 等歸到該區塊，
// nutrients.<營養素> 顯示在該營養素下方，其餘顯示在上方
const FOOD_FIELDS = ['kind', 'name', 'brand', 'base_amount', 'base_unit', 'units', 'ingredients']
const NUTRIENT_FIELDS = NUTRIENTS.map((n) => `nutrients.${n.key}`)
const foodField = computed(() => {
  const full = routed.value?.field ?? ''
  if (NUTRIENT_FIELDS.includes(full)) return full
  const f = full.split(/[.[]/)[0]
  return FOOD_FIELDS.includes(f) ? f : ''
})
const foodErrors = computed<Record<string, string>>(() =>
  foodField.value && routed.value ? { [foodField.value]: routed.value.message } : {},
)
const foodGeneral = computed(() => (routed.value && !foodField.value ? routed.value.message : ''))

function build(): SettingsOp {
  const t = (s: string | null | undefined) => (s ?? '').trim()
  // 空值欄位一律不帶
  const pick = (base: SettingsOp, fields: Partial<Record<keyof SettingsOp, string | null | undefined>>) => {
    const op: SettingsOp = { ...base }
    for (const [k, v] of Object.entries(fields)) if (t(v)) (op as unknown as Record<string, string>)[k] = t(v)
    return op
  }
  const id = orig.id === undefined ? {} : { id: orig.id }
  switch (orig.op) {
    case 'category_create': {
      // 原本沒帶幣別、目前仍是預設 TWD 時不帶，避免其他修改讓描述多出幣別
      const keepCurrency = showCurrency.value && (currency.value !== 'TWD' || !!orig.currency)
      return pick(orig.ref === undefined ? { op: orig.op } : { op: orig.op, ref: orig.ref }, {
        kind: kind.value,
        name: name.value,
        parent_id: showParent.value ? parent.value : '',
        nature: showNature.value ? nature.value : '',
        currency: keepCurrency ? currency.value : '',
      })
    }
    case 'category_rename':
      return pick({ op: orig.op, ...id }, { name: name.value })
    case 'category_merge':
      return pick({ op: orig.op }, { id: target.value, into: into.value })
    case 'category_archive':
    case 'food_archive':
      return pick({ op: orig.op }, { id: target.value })
    case 'budget_rule_create':
      return pick(
        { op: orig.op },
        { expense_category_id: expense.value, budget_id: budget.value, effective_from: from.value },
      )
    case 'nutrient_target_set':
      return pick({ op: orig.op, nutrient: orig.nutrient }, { min: min.value, max: max.value })
    default:
      return orig
  }
}

// 正規化後比較：去掉空值、固定鍵序
function normalize(op: SettingsOp): string {
  const o: Record<string, unknown> = { ...op }
  const keys = Object.keys(o)
    .filter((k) => o[k] !== undefined && o[k] !== null && o[k] !== '')
    .sort()
  return JSON.stringify(keys.map((k) => [k, o[k]]))
}

function save() {
  if (props.busy || loadError.value) return
  localErrors.value = {}
  if (orig.op === 'category_merge' && !into.value) {
    localErrors.value = { into: '請選擇合併目標' }
    return
  }
  const op = build()
  if (normalize(op) === normalize(orig)) emit('cancel')
  else emit('save', op)
}
</script>

<template>
  <FoodForm
    v-if="isFood && foodInitial"
    :initial="foodInitial"
    :exclude="foodExclude"
    :busy="busy"
    :errors="foodErrors"
    :general="foodGeneral"
    :draft-foods="draftFoods"
    :name-of="foodNameOf"
    :hide-submit="confirmingRemove"
    @submit="submitFood"
  >
    <template #actions>
      <SettingsOpFooter
        v-model:confirming="confirmingRemove"
        :busy="busy"
        :removable="payload.ops.length > 1"
        @cancel="emit('cancel')"
        @remove="emit('remove')"
      />
    </template>
  </FoodForm>
  <form v-else class="editor" novalidate @submit.prevent="save">
    <p v-if="loadError" class="err top-err" role="alert">
      {{ loadError }}
      <button type="button" class="retry" @click="retryLoad">重試</button>
    </p>
    <p v-if="topError" class="err top-err" role="alert">{{ topError }}</p>

    <template v-if="orig.op === 'category_create'">
      <FormField label="種類" :error="err('kind')">
        <select v-model="kind" @change="onKind">
          <option v-for="k in KINDS" :key="k.key" :value="k.key">{{ k.label }}</option>
        </select>
      </FormField>
      <FormField label="名稱" :error="err('name')"><input v-model="name" type="text" maxlength="50" /></FormField>
      <FormField v-if="showParent" label="上層分類" :error="err('parent_id')">
        <select v-model="parent" @change="onParent">
          <option value="">無</option>
          <option v-for="c in parentChoices" :key="c.value" :value="c.value">{{ c.label }}</option>
        </select>
      </FormField>
      <FormField v-if="showNature" label="資金性質" :error="err('nature')">
        <select v-model="nature">
          <option value=""></option>
          <option v-for="(label, k) in NATURES" :key="k" :value="k">{{ label }}</option>
        </select>
      </FormField>
      <FormField v-if="showCurrency" label="幣別" :error="err('currency')">
        <select v-model="currency">
          <option value="TWD">TWD</option>
          <option value="USD">USD</option>
        </select>
      </FormField>
    </template>

    <template v-else-if="orig.op === 'category_rename'">
      <div class="ro">
        <span class="ro-lbl">分類</span>
        <span>{{ nameOf(orig.id) }}</span>
      </div>
      <FormField label="名稱" :error="err('name')"><input v-model="name" type="text" maxlength="50" /></FormField>
    </template>

    <template v-else-if="orig.op === 'category_merge' || orig.op === 'category_archive'">
      <FormField :label="orig.op === 'category_merge' ? '被合併的分類' : '要封存的分類'" :error="err('id')">
        <select v-model="target" @change="onSource">
          <option v-if="targetExtra" :value="targetExtra.value">{{ targetExtra.label }}</option>
          <optgroup v-for="g in groups" :key="g.label" :label="g.label">
            <option v-for="c in g.items" :key="c.value" :value="c.value">{{ c.label }}</option>
          </optgroup>
        </select>
      </FormField>
      <FormField v-if="orig.op === 'category_merge'" label="合併到" :error="err('into')">
        <select v-model="into">
          <option value=""></option>
          <option v-for="c in intoChoices" :key="c.value" :value="c.value">{{ c.label }}</option>
        </select>
      </FormField>
    </template>

    <template v-else-if="orig.op === 'budget_rule_create'">
      <FormField label="支出分類" :error="err('expense_category_id')">
        <select v-model="expense">
          <option v-for="c in expenseChoices" :key="c.value" :value="c.value">{{ c.label }}</option>
        </select>
      </FormField>
      <FormField label="預算" :error="err('budget_id')">
        <select v-model="budget">
          <option v-for="c in budgetChoices" :key="c.value" :value="c.value">{{ c.label }}</option>
        </select>
      </FormField>
      <FormField label="生效日" :error="err('effective_from')"><input v-model="from" type="date" /></FormField>
    </template>

    <template v-else-if="orig.op === 'nutrient_target_set'">
      <div class="ro">
        <span class="ro-lbl">營養素</span>
        <span>{{ nutrient?.label ?? orig.nutrient }}</span>
      </div>
      <FormField :label="`下限（${nutrient?.unit ?? ''}）`" :error="err('min')">
        <input v-model="min" type="text" inputmode="decimal" />
      </FormField>
      <FormField :label="`上限（${nutrient?.unit ?? ''}）`" :error="err('max')">
        <input v-model="max" type="text" inputmode="decimal" />
      </FormField>
    </template>

    <template v-else-if="orig.op === 'food_archive'">
      <div class="ro">
        <span class="ro-lbl">食品</span>
        <span class="ro-row">
          <span>{{ foodName }}</span>
          <Button v-if="!picking" variant="secondary" :disabled="busy" @click="picking = true">更換</Button>
        </span>
      </div>
      <p v-if="err('id')" class="err" role="alert">{{ err('id') }}</p>
      <FoodPicker v-if="picking" :page-size="8" label="更換" scope="mine" :disabled="busy" @pick="pickFood" @cancel="picking = false" />
    </template>

    <SettingsOpFooter
      :busy="busy"
      :removable="payload.ops.length > 1"
      show-save
      :save-disabled="!!loadError"
      @cancel="emit('cancel')"
      @remove="emit('remove')"
    />
  </form>
</template>

<style scoped>
.editor {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.editor select,
.editor input[type='text'],
.editor input[type='date'] {
  min-height: var(--tap);
  padding: 0 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  background: var(--bg);
  color: var(--text);
  font: inherit;
}
.ro {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.ro-lbl {
  font-size: var(--fs-body-sm);
  font-weight: 600;
}
.ro-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.err {
  margin: 0;
  color: var(--danger);
  font-size: var(--fs-md);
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
</style>
