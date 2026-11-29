<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ApiError } from '../lib/api'
import { useCatalog, type Category } from '../lib/catalog'
import { NUTRIENTS, type Food } from '../lib/diet'
import { categoryChoices, routeError, type Choice } from '../lib/settingsEdit'
import { makeNameOf, type SettingsOp, type SettingsPayload } from '../lib/settingsOps'
import Button from './Button.vue'
import FoodPicker from './FoodPicker.vue'
import FormField from './FormField.vue'

const props = defineProps<{
  payload: SettingsPayload
  index: number
  busy: boolean
  error: ApiError | null
}>()
const emit = defineEmits<{ save: [op: SettingsOp]; remove: []; cancel: [] }>()

const KINDS = [
  { key: 'expense', label: '支出' },
  { key: 'income', label: '收入' },
  { key: 'budget', label: '預算' },
  { key: 'tag', label: '標籤' },
]
const NATURES: Record<string, string> = { consumption: '消費', business_cost: '事業成本' }
// 各操作的表單欄位；不在其中的錯誤欄位顯示在上方
const FIELDS: Record<string, string[]> = {
  category_create: ['kind', 'name', 'parent_id', 'nature', 'currency'],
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
const confirming = ref(false)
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

// 合併來源的種類與幣別：資料庫分類或同草稿新增的分類
function sourceInfo(id: string): { kind: string; currency: string | null } | null {
  const c = allCats.value.find((x) => x.id === id)
  if (c) return { kind: c.kind, currency: c.kind === 'budget' ? (c.currency ?? null) : null }
  if (!id.startsWith('ref:')) return null
  const op = props.payload.ops.find((o, j) => j < props.index && o.op === 'category_create' && o.ref === id.slice(4))
  if (!op?.kind) return null
  if (op.kind !== 'budget') return { kind: op.kind, currency: null }
  if (op.currency) return { kind: 'budget', currency: op.currency }
  const pid = op.parent_id
  if (pid?.startsWith('ref:')) {
    const p = props.payload.ops.find((o, j) => j < props.index && o.op === 'category_create' && o.ref === pid.slice(4))
    return { kind: 'budget', currency: p?.currency ?? 'TWD' }
  }
  if (pid) return { kind: 'budget', currency: allCats.value.find((x) => x.id === pid)?.currency ?? null }
  return { kind: 'budget', currency: 'TWD' }
}
const mergeTargets = computed(() => {
  const info = sourceInfo(target.value)
  return info ? choices({ kind: info.kind, currency: info.currency, excludeId: target.value }) : []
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

// 錯誤
const routed = computed(() => (props.error ? routeError(props.error, props.index, props.payload) : null))
const inForm = computed(() => !!routed.value?.field && (FIELDS[orig.op] ?? []).includes(routed.value.field))
const topError = computed(() => (routed.value && !inForm.value ? routed.value.message : ''))
const err = (f: string) => localErrors.value[f] || (inForm.value && routed.value?.field === f ? routed.value.message : '')

function build(): SettingsOp {
  const t = (s: string | null | undefined) => (s ?? '').trim()
  switch (orig.op) {
    case 'category_create': {
      const op: SettingsOp = { op: orig.op }
      if (orig.ref !== undefined) op.ref = orig.ref
      op.kind = kind.value
      op.name = t(name.value)
      if (showParent.value && parent.value) op.parent_id = parent.value
      if (showNature.value && nature.value) op.nature = nature.value
      if (showCurrency.value && currency.value) op.currency = currency.value
      return op
    }
    case 'category_rename':
      return { op: orig.op, id: orig.id, name: t(name.value) }
    case 'category_merge':
      return { op: orig.op, id: target.value, into: into.value }
    case 'category_archive':
    case 'food_archive':
      return { op: orig.op, id: target.value }
    case 'budget_rule_create':
      return { op: orig.op, expense_category_id: expense.value, budget_id: budget.value, effective_from: from.value }
    case 'nutrient_target_set': {
      const op: SettingsOp = { op: orig.op, nutrient: orig.nutrient }
      if (t(min.value)) op.min = t(min.value)
      if (t(max.value)) op.max = t(max.value)
      return op
    }
    default:
      return orig
  }
}

// 正規化後比較：去掉空值、固定鍵序；頂層預算未帶幣別視為 TWD
function normalize(op: SettingsOp): string {
  const o: Record<string, unknown> = { ...op }
  if (o.op === 'category_create' && o.kind === 'budget' && !o.parent_id && !o.currency) o.currency = 'TWD'
  const keys = Object.keys(o)
    .filter((k) => o[k] !== undefined && o[k] !== null && o[k] !== '')
    .sort()
  return JSON.stringify(keys.map((k) => [k, o[k]]))
}

function save() {
  if (props.busy) return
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
  <form class="editor" novalidate @submit.prevent="save">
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

    <div v-if="confirming" class="actions">
      <span class="confirm">移除後無法復原</span>
      <Button variant="secondary" :disabled="busy" @click="confirming = false">取消</Button>
      <Button variant="danger" :disabled="busy" @click="emit('remove')">確定移除</Button>
    </div>
    <div v-else class="actions">
      <Button v-if="payload.ops.length > 1" class="remove" variant="danger" :disabled="busy" @click="confirming = true">移除這一項</Button>
      <Button variant="secondary" :disabled="busy" @click="emit('cancel')">取消</Button>
      <Button type="submit" :disabled="busy">儲存</Button>
    </div>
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
.actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
}
.remove,
.confirm {
  margin-right: auto;
}
</style>
