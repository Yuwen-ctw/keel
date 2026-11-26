<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { api } from '../../lib/api'
import { todayTaipei } from '../../lib/dates'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import Button from '../../components/Button.vue'
import FormField from '../../components/FormField.vue'
import Sheet from '../../components/Sheet.vue'

interface Rule {
  id: string
  expense_category_id: string
  budget_id: string
  effective_from: string
}
interface Cat {
  id: string
  name: string
  parent_id: string | null
  currency?: string | null
  status: string
}

const rules = useResource(async () => (await api<{ items: Rule[] }>('GET', '/v1/budget-rules')).items)
const expense = useResource(async () => (await api<{ items: Cat[] }>('GET', '/v1/categories?kind=expense')).items)
const budget = useResource(async () => (await api<{ items: Cat[] }>('GET', '/v1/categories?kind=budget')).items)

function label(list: Cat[] | null, id: string): string {
  const c = list?.find((x) => x.id === id)
  if (!c) return '（已不存在）'
  const p = c.parent_id ? list?.find((x) => x.id === c.parent_id) : undefined
  const name = p ? `${p.name}／${c.name}` : c.name
  return c.currency === 'USD' ? `${name}（USD）` : name
}
const sorted = computed(() =>
  [...(rules.data.value ?? [])].sort((a, b) => b.effective_from.localeCompare(a.effective_from)),
)
const expenseChoices = computed(() => (expense.data.value ?? []).filter((c) => c.status === 'active'))
const budgetChoices = computed(() => (budget.data.value ?? []).filter((c) => c.status === 'active'))
const loadError = computed(() => rules.error.value ?? expense.error.value ?? budget.error.value)
function retry() {
  void rules.reload()
  void expense.reload()
  void budget.reload()
}

const show = ref(false)
const f = reactive({ expense: '', budget: '', from: '' })
const form = useFormErrors(['expense_category_id', 'budget_id', 'effective_from'])
function open() {
  Object.assign(f, { expense: '', budget: '', from: todayTaipei() })
  form.clear()
  show.value = true
}
async function submit() {
  // 必選欄位先在前端檢查，錯誤顯示在欄位下方
  form.clear()
  if (!f.expense) form.errors.expense_category_id = '請選擇消費類型'
  if (!f.budget) form.errors.budget_id = '請選擇預算'
  if (!f.expense || !f.budget) return
  const ok = await form.run(() =>
    api('POST', '/v1/budget-rules', { expense_category_id: f.expense, budget_id: f.budget, effective_from: f.from }),
  )
  if (ok) {
    show.value = false
    await rules.reload()
  }
}
</script>

<template>
  <div class="st-page">
    <div class="st-bar">
      <p class="st-muted">指定消費類型從哪天起歸入哪個預算；同一類型取生效日最近的一筆。</p>
      <Button data-testid="add-rule" @click="open">新增規則</Button>
    </div>

    <p v-if="loadError" class="st-err" role="alert">
      {{ loadError.message }}
      <button type="button" class="st-link" @click="retry">重試</button>
    </p>
    <p v-else-if="!rules.data.value" class="st-muted">載入中…</p>
    <p v-else-if="sorted.length === 0" class="st-muted">還沒有預算規則</p>
    <ul v-else class="st-list">
      <li v-for="r in sorted" :key="r.id" class="st-row" data-testid="rule-row">
        <div class="st-main">
          <span>{{ label(expense.data.value, r.expense_category_id) }} → {{ label(budget.data.value, r.budget_id) }}</span>
          <span class="st-sub">生效日 {{ r.effective_from }}</span>
        </div>
      </li>
    </ul>

    <Sheet v-model="show" title="新增預算規則">
      <form class="st-form" novalidate @submit.prevent="submit">
        <p v-if="form.general.value" class="st-err" role="alert">{{ form.general.value }}</p>
        <FormField label="消費類型" :error="form.errors.expense_category_id">
          <select v-model="f.expense">
            <option value="">請選擇</option>
            <option v-for="c in expenseChoices" :key="c.id" :value="c.id">{{ label(expense.data.value, c.id) }}</option>
          </select>
        </FormField>
        <FormField label="預算" :error="form.errors.budget_id">
          <select v-model="f.budget">
            <option value="">請選擇</option>
            <option v-for="c in budgetChoices" :key="c.id" :value="c.id">{{ label(budget.data.value, c.id) }}</option>
          </select>
        </FormField>
        <FormField label="生效日" :error="form.errors.effective_from"><input v-model="f.from" type="date" /></FormField>
        <Button type="submit" variant="primary" block :disabled="form.busy.value">建立</Button>
      </form>
    </Sheet>
  </div>
</template>
