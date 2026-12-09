<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { catalogList, useCatalog, type Category } from '../../lib/catalog'
import { NATURES } from '../../lib/categoryLabels'
import { NUTRIENTS, type Food } from '../../lib/diet'
import { cachedFood, loadFood } from '../../lib/foodCache'
import { foodFormValue, type FoodFormValue } from '../../lib/foodForm'
import { catalogCtx } from '../../lib/items/ctx'
import { FAILED_TEXT, LOADING_TEXT } from '../../lib/items/format'
import { SETTINGS_DEFS, settingsKind, settingsOriginal, type SettingsItem } from '../../lib/items/settings'
import type { IngredientSource } from '../../lib/recipeTotals'
import { categoryChoices, categoryCreateShows, categoryCurrency, toFoodInput, type Choice } from '../../lib/settingsEdit'
import { makeFoodNameOf, makeNameOf, type SettingsFood, type SettingsOp } from '../../lib/settingsOps'
import Button from '../Button.vue'
import FoodPicker from '../FoodPicker.vue'
import ItemField from '../ItemField.vue'
import FoodFields from './FoodFields.vue'
import { useOriginal } from './useFieldModel'

// 九種設定 op 的受控欄位區：值為整個設定項目（op 與所在的草稿），每次輸入都送出新物件。
// 原值取自草稿本身（settingsOriginal）或目前的食品（修改食品）：與原值不同的欄位黃底並可還原。
// 食品的新增與修改以 FoodFields 編輯 op.food（存表單值，送出時由外框整理）；食材讀取中送出 blocked
const props = defineProps<{
  modelValue: SettingsItem
  errors?: Record<string, string>
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [SettingsItem]; blocked: [boolean] }>()

const KINDS = [
  { key: 'expense', label: '支出' },
  { key: 'income', label: '收入' },
  { key: 'budget', label: '預算' },
  { key: 'tag', label: '標籤' },
]

const op = computed(() => props.modelValue.op)
const payload = computed(() => props.modelValue.settings)
const index = computed(() => props.modelValue.index)
const nameOf = computed(() => makeNameOf(payload.value))
const err = (f: string) => props.errors?.[f]

function setOp(patch: Partial<SettingsOp>) {
  emit('update:modelValue', { ...props.modelValue, op: { ...op.value, ...patch } })
}
// 文字與下拉欄位的 v-model；空值顯示為空字串
const bindOp = (key: keyof SettingsOp, after?: (v: string) => Partial<SettingsOp>) =>
  computed({
    get: () => (op.value[key] as string | null | undefined) ?? '',
    set: (v: string) => setOp({ [key]: v, ...after?.(v) }),
  })

const catalog = useCatalog()
const byKind = computed<Record<string, Category[]>>(() => ({
  expense: catalog.expense.data.value ?? [],
  income: catalog.income.data.value ?? [],
  budget: catalog.budget.data.value ?? [],
  tag: catalog.tag.data.value ?? [],
}))
const allCats = computed(() => KINDS.flatMap((k) => byKind.value[k.key]))
const choices = (opts: Parameters<typeof categoryChoices>[3]) =>
  categoryChoices(allCats.value, payload.value, index.value, opts)

// 目前值不在選項中（例如已封存）時補在最前面
function current(list: Choice[], value: string): Choice | null {
  return value && !list.some((c) => c.value === value) ? { value, label: nameOf.value(value) } : null
}
const withCurrent = (list: Choice[], value: string) => {
  const c = current(list, value)
  return c ? [c, ...list] : list
}

// 原值比對：欄位文字取自設定 op 的定義
const ctx = computed(() =>
  catalogCtx({ expenseCats: catalogList(catalog.expense), budgetCats: catalogList(catalog.budget) }),
)
const { mark, restore, patchAt } = useOriginal<SettingsItem>({
  value: () => props.modelValue,
  original: () => {
    const o = settingsOriginal(props.modelValue)
    return o ? ({ op: o } as Partial<SettingsItem>) : undefined
  },
  set: (patch) => emit('update:modelValue', { ...props.modelValue, ...patch }),
  def: () => SETTINGS_DEFS[settingsKind(op.value)],
  ctx: () => ctx.value,
})
// 還原內容：只把 op 的這個鍵設回原值
const orig = (key: keyof SettingsOp) => mark(key, patchAt('op', key))
const back = (key: keyof SettingsOp) => restore(key, patchAt('op', key))

// category_create
// 換種類時清掉上層、資金性質，幣別回到預設
const kindValue = computed(() => op.value.kind ?? 'expense')
const kindModel = computed({
  get: () => kindValue.value,
  set: (v: string) => setOp({ kind: v, parent_id: '', nature: '', currency: 'TWD' }),
})
const name = bindOp('name')
const parent = bindOp('parent_id', (v) => (v ? { currency: 'TWD' } : {}))
const nature = bindOp('nature')
const currency = computed({ get: () => op.value.currency ?? 'TWD', set: (v: string) => setOp({ currency: v }) })
const shows = computed(() => categoryCreateShows(op.value))
const parentChoices = computed(() => withCurrent(choices({ kind: kindValue.value, topOnly: true }), parent.value))

// 四種分類依種類分組（合併來源、封存目標）
const groups = computed(() => KINDS.map((k) => ({ label: k.label, items: choices({ kind: k.key }) })))
const targetExtra = computed(() => current(groups.value.flatMap((g) => g.items), target.value))

// 合併來源的種類：資料庫分類或同草稿新增的分類
function sourceKind(id: string): string | undefined {
  const c = allCats.value.find((x) => x.id === id)
  if (c) return c.kind
  if (!id.startsWith('ref:')) return undefined
  return payload.value.ops.find((o, j) => j < index.value && o.op === 'category_create' && o.ref === id.slice(4))?.kind
}
function mergeTargetsOf(source: string): Choice[] {
  const k = sourceKind(source)
  if (!k) return []
  const cur = categoryCurrency(allCats.value, payload.value, source, index.value)
  return choices({ kind: k, currency: cur, excludeId: source })
}
// 換被合併的分類時，合併目標不在新的可選清單內就清掉
const target = bindOp('id', (id) =>
  op.value.op === 'category_merge' && !mergeTargetsOf(id).some((c) => c.value === op.value.into) ? { into: '' } : {},
)
const into = bindOp('into')
const intoChoices = computed(() => withCurrent(mergeTargetsOf(target.value), into.value))

// budget_rule_create
const expense = bindOp('expense_category_id')
const budget = bindOp('budget_id')
const from = bindOp('effective_from')
const expenseChoices = computed(() => withCurrent(choices({ kind: 'expense' }), expense.value))
const budgetChoices = computed(() => withCurrent(choices({ kind: 'budget' }), budget.value))

// nutrient_target_set
const nutrient = computed(() => NUTRIENTS.find((n) => n.key === op.value.nutrient))
const min = bindOp('min')
const max = bindOp('max')

// food_create、food_update
const isFood = computed(() => op.value.op === 'food_create' || op.value.op === 'food_update')
const foodValue = computed(() => foodFormValue(op.value.food ?? {}))
const setFood = (v: FoodFormValue) => setOp({ food: v as SettingsFood })
const foodExclude = computed(() => (op.value.op === 'food_update' && op.value.id ? [op.value.id] : []))
const foodNameOf = computed(() => makeFoodNameOf(payload.value))
// 同草稿較前面新增的食品，供料理食材以 ref:<代稱> 引用
const draftFoods = computed(() => {
  const out: Record<string, IngredientSource & { name: string }> = {}
  payload.value.ops.forEach((o, j) => {
    if (j < index.value && o.op === 'food_create' && o.ref && o.food)
      out[`ref:${o.ref}`] = { ...toFoodInput(o.food), name: o.food.name ?? '' }
  })
  return out
})
// 修改食品的原值：目前的食品（食品快取）；讀取中「…」、讀取失敗「（無法讀取）」，讀到後逐欄比對
const updateId = computed(() => (op.value.op === 'food_update' && op.value.id ? op.value.id : null))
watch(updateId, (id) => id && void loadFood(id), { immediate: true })
const currentFood = computed(() => (updateId.value ? cachedFood(updateId.value) : undefined))
const foodOriginal = computed(() => (currentFood.value ? foodFormValue(toFoodInput(currentFood.value)) : undefined))
const foodStatus = computed(() => {
  if (!updateId.value) return ''
  if (currentFood.value === undefined) return LOADING_TEXT
  return currentFood.value === null ? FAILED_TEXT : ''
})

// food_archive：選取的食品名稱記在這個項目的名稱對照，列與欄位都顯示新名稱
const picking = ref(false)
watch(() => props.modelValue.index, () => (picking.value = false))
function pickFood(f: Food) {
  picking.value = false
  emit('update:modelValue', {
    ...props.modelValue,
    op: { ...op.value, id: f.id },
    settings: { ...payload.value, names: { ...payload.value.names, [f.id]: f.name } },
  })
}
// 顯示在欄位下的錯誤鍵（依目前顯示的欄位）：其餘錯誤由彈窗顯示在表單上方
const foodFields = ref<{ errorKeys: string[] } | null>(null)
const OP_ERROR_KEYS: Record<string, string[]> = {
  category_rename: ['name'],
  category_merge: ['id', 'into'],
  category_archive: ['id'],
  budget_rule_create: ['expense_category_id', 'budget_id', 'effective_from'],
  nutrient_target_set: ['min', 'max'],
  food_archive: ['id'],
}
defineExpose({
  errorKeys: computed<string[]>(() => {
    if (isFood.value) return foodFields.value?.errorKeys ?? []
    if (op.value.op !== 'category_create') return OP_ERROR_KEYS[op.value.op] ?? []
    const s = shows.value
    return ['kind', 'name', ...(s.parent ? ['parent_id'] : []), ...(s.nature ? ['nature'] : []), ...(s.currency ? ['currency'] : [])]
  }),
})
</script>

<template>
  <div class="ops">
    <template v-if="isFood">
      <p v-if="foodStatus" class="food-orig">原本：{{ foodStatus }}</p>
      <FoodFields
        ref="foodFields"
        :model-value="foodValue"
        :errors="errors"
        :disabled="disabled"
        :exclude="foodExclude"
        :draft-foods="draftFoods"
        :name-of="foodNameOf"
        :original="foodOriginal"
        @update:model-value="setFood"
        @blocked="emit('blocked', $event)"
      />
    </template>

    <template v-else-if="op.op === 'category_create'">
      <ItemField label="種類" :error="err('kind')">
        <select v-model="kindModel" name="kind" :disabled="disabled">
          <option v-for="k in KINDS" :key="k.key" :value="k.key">{{ k.label }}</option>
        </select>
      </ItemField>
      <ItemField label="名稱" :error="err('name')">
        <input v-model="name" type="text" name="name" maxlength="50" :disabled="disabled" />
      </ItemField>
      <ItemField v-if="shows.parent" label="上層分類" :error="err('parent_id')">
        <select v-model="parent" name="parent_id" :disabled="disabled">
          <option value="">無</option>
          <option v-for="c in parentChoices" :key="c.value" :value="c.value">{{ c.label }}</option>
        </select>
      </ItemField>
      <ItemField v-if="shows.nature" label="資金性質" :error="err('nature')">
        <select v-model="nature" name="nature" :disabled="disabled">
          <option value=""></option>
          <option v-for="(label, k) in NATURES" :key="k" :value="k">{{ label }}</option>
        </select>
      </ItemField>
      <ItemField v-if="shows.currency" label="幣別" :error="err('currency')">
        <select v-model="currency" name="currency" :disabled="disabled">
          <option value="TWD">TWD</option>
          <option value="USD">USD</option>
        </select>
      </ItemField>
    </template>

    <template v-else-if="op.op === 'category_rename'">
      <div class="ro">
        <span class="ro-lbl">分類</span>
        <span>{{ nameOf(op.id) }}</span>
      </div>
      <ItemField label="名稱" :error="err('name')" :original="orig('name')" :disabled="disabled" @restore="back('name')">
        <input v-model="name" type="text" name="name" maxlength="50" :disabled="disabled" />
      </ItemField>
    </template>

    <template v-else-if="op.op === 'category_merge' || op.op === 'category_archive'">
      <ItemField :label="op.op === 'category_merge' ? '被合併的分類' : '要封存的分類'" :error="err('id')">
        <select v-model="target" name="id" :disabled="disabled">
          <option v-if="targetExtra" :value="targetExtra.value">{{ targetExtra.label }}</option>
          <optgroup v-for="g in groups" :key="g.label" :label="g.label">
            <option v-for="c in g.items" :key="c.value" :value="c.value">{{ c.label }}</option>
          </optgroup>
        </select>
      </ItemField>
      <ItemField v-if="op.op === 'category_merge'" label="合併到" :error="err('into')">
        <select v-model="into" name="into" :disabled="disabled">
          <option value=""></option>
          <option v-for="c in intoChoices" :key="c.value" :value="c.value">{{ c.label }}</option>
        </select>
      </ItemField>
    </template>

    <template v-else-if="op.op === 'budget_rule_create'">
      <ItemField label="支出分類" :error="err('expense_category_id')">
        <select v-model="expense" name="expense_category_id" :disabled="disabled">
          <option v-for="c in expenseChoices" :key="c.value" :value="c.value">{{ c.label }}</option>
        </select>
      </ItemField>
      <ItemField label="預算" :error="err('budget_id')" :original="orig('budget_id')" :disabled="disabled" @restore="back('budget_id')">
        <select v-model="budget" name="budget_id" :disabled="disabled">
          <option v-for="c in budgetChoices" :key="c.value" :value="c.value">{{ c.label }}</option>
        </select>
      </ItemField>
      <ItemField label="生效日" :error="err('effective_from')">
        <input v-model="from" type="date" name="effective_from" :disabled="disabled" />
      </ItemField>
    </template>

    <template v-else-if="op.op === 'nutrient_target_set'">
      <div class="ro">
        <span class="ro-lbl">營養素</span>
        <span>{{ nutrient?.label ?? op.nutrient }}</span>
      </div>
      <ItemField :label="`下限（${nutrient?.unit ?? ''}）`" :error="err('min')" :original="orig('min')" :disabled="disabled" @restore="back('min')">
        <input v-model="min" type="text" inputmode="decimal" name="min" :disabled="disabled" />
      </ItemField>
      <ItemField :label="`上限（${nutrient?.unit ?? ''}）`" :error="err('max')" :original="orig('max')" :disabled="disabled" @restore="back('max')">
        <input v-model="max" type="text" inputmode="decimal" name="max" :disabled="disabled" />
      </ItemField>
    </template>

    <template v-else-if="op.op === 'food_archive'">
      <div class="ro">
        <span class="ro-lbl">食品</span>
        <span class="ro-row">
          <span>{{ nameOf(op.id) }}</span>
          <Button v-if="!picking" variant="secondary" :disabled="disabled" @click="picking = true">更換</Button>
        </span>
      </div>
      <p v-if="err('id')" class="err" role="alert">{{ err('id') }}</p>
      <FoodPicker v-if="picking" :page-size="8" label="更換" scope="mine" :disabled="disabled" @pick="pickFood" @cancel="picking = false" />
    </template>
  </div>
</template>

<style scoped>
.ops {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.ops select,
.ops input[type='text'],
.ops input[type='date'] {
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
.food-orig {
  margin: 0;
  padding: 6px 8px;
  border-radius: var(--radius-input);
  background: var(--bg-subtle);
  color: var(--text-muted);
  font-size: var(--fs-md);
}
</style>
