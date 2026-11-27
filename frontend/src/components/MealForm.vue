<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { api, ApiError } from '../lib/api'
import { fromTaipeiLocal, todayTaipei, toTaipeiLocal } from '../lib/dates'
import { MEAL_TAG_LABEL, NUTRIENTS, scaleDecimal, type Nutrients } from '../lib/diet'
import type { DietEntry, EventDoc } from '../lib/events'
import { showError } from '../lib/notice'
import Button from './Button.vue'
import FormField from './FormField.vue'
import Sheet from './Sheet.vue'

// draft：修改草稿中的一筆，整份 payload 以 PUT 寫回（需 event 與 index）。
// posted：修改已入帳的紀錄，建立 meal_amendment 後立即確認。
const props = defineProps<{ entry?: DietEntry; mode: 'draft' | 'posted'; event?: EventDoc; index?: number }>()
const emit = defineEmits<{ saved: []; cancel: [] }>()

const base: DietEntry = props.entry ?? {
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

const form = reactive({
  eaten_at: toTaipeiLocal(base.eaten_at),
  meal_tag: base.meal_tag ?? '',
  name: base.name,
  quantity: base.quantity ?? '',
  unit: base.unit ?? '',
  note: base.note ?? '',
  nutrients: { ...base.nutrients } as Nutrients,
})
const hasFood = !!(base.food_id || base.food_ref)
const custom = ref(false)
const locked = computed(() => hasFood && !custom.value)
const saving = ref(false)
const errors = ref<Record<string, string>>({})

function nutrientsChanged(): boolean {
  return NUTRIENTS.some((n) => form.nutrients[n.key].trim() !== String(base.nutrients[n.key]))
}

function validate(): boolean {
  errors.value = {}
  if (form.name.trim() === '') errors.value.name = '請輸入品名'
  if (form.eaten_at === '') errors.value.eaten_at = '請選擇時間'
  // 已入帳紀錄的修改不能把份量或單位清空（後端只允許清空餐別與備註）
  if (props.mode === 'posted') {
    if (base.quantity && form.quantity.trim() === '') errors.value.quantity = '請輸入數量'
    if (base.unit && form.unit.trim() === '') errors.value.unit = '請輸入單位'
  }
  return Object.keys(errors.value).length === 0
}

function trimmedNutrients(): Nutrients {
  return Object.fromEntries(NUTRIENTS.map((n) => [n.key, form.nutrients[n.key].trim() || '0'])) as Nutrients
}

function fail(e: unknown) {
  if (e instanceof ApiError) errors.value = { ...errors.value, [e.field?.split('.').pop() ?? '']: e.message }
  else showError(e)
}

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
  if (!locked.value) {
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
  const entries = (diet.entries ?? []).map((x, i) => (i === props.index ? edited : x))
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
let pending: { id: string; set: string } | null = null

async function savePosted() {
  if (!props.entry?.id) return
  const set: Record<string, unknown> = {}
  const when = fromTaipeiLocal(form.eaten_at)
  if (toTaipeiLocal(when) !== toTaipeiLocal(base.eaten_at)) set.eaten_at = when
  if ((form.meal_tag || null) !== base.meal_tag) set.meal_tag = form.meal_tag || null
  if (form.name.trim() !== base.name) set.name = form.name.trim()
  if ((form.quantity.trim() || null) !== base.quantity) set.quantity = form.quantity.trim() || null
  if ((form.unit.trim() || null) !== base.unit) set.unit = form.unit.trim() || null
  if (form.note !== (base.note ?? '')) set.note = form.note
  if (!locked.value && (custom.value || nutrientsChanged())) set.nutrients = trimmedNutrients()
  if (Object.keys(set).length === 0) {
    if (pending) {
      await api('POST', `/v1/events/${pending.id}/discard`)
      pending = null
    }
    return
  }
  await commitAmendment({ diet: { amendments: [{ target_id: props.entry.id, set }] } })
}

// 建立（或沿用）修改提案草稿並立即確認；確認失敗時保留草稿，重試不會產生多個
async function commitAmendment(payload: unknown) {
  const key = JSON.stringify(payload)
  const body = { kind: 'meal_amendment', occurred_on: todayTaipei(), note: '', payload }
  if (!pending) {
    const created = await api<{ id: string }>('POST', '/v1/events', body)
    pending = { id: created.id, set: key }
  } else if (pending.set !== key) {
    await api('PUT', `/v1/events/${pending.id}`, body)
    pending.set = key
  }
  await api('POST', `/v1/events/${pending.id}/confirm`)
  pending = null
}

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

async function submit() {
  if (saving.value || !validate()) return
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
    <FormField label="時間" :error="errors.eaten_at">
      <input v-model="form.eaten_at" type="datetime-local" name="eaten_at" :aria-invalid="!!errors.eaten_at" />
    </FormField>
    <FormField label="餐別">
      <select v-model="form.meal_tag" name="meal_tag">
        <option value="">未指定</option>
        <option v-for="(label, k) in MEAL_TAG_LABEL" :key="k" :value="k">{{ label }}</option>
      </select>
    </FormField>
    <FormField label="品名" :error="errors.name">
      <input v-model="form.name" type="text" name="name" :aria-invalid="!!errors.name" />
    </FormField>
    <div class="pair">
      <FormField label="數量" :error="errors.quantity">
        <input v-model="form.quantity" type="text" inputmode="decimal" name="quantity" :aria-invalid="!!errors.quantity" />
      </FormField>
      <FormField label="單位" :error="errors.unit">
        <input v-model="form.unit" type="text" name="unit" :aria-invalid="!!errors.unit" />
      </FormField>
    </div>

    <fieldset class="nutrients">
      <legend>營養素</legend>
      <p v-if="locked" class="lock">
        <span>依食物庫計算</span>
        <Button variant="secondary" @click="custom = true">改成自訂營養</Button>
      </p>
      <FormField v-for="n in NUTRIENTS" :key="n.key" :label="`${n.label}（${n.unit}）`" :error="errors[n.key]">
        <input
          v-model="form.nutrients[n.key]"
          type="text"
          inputmode="decimal"
          :name="`nutrient_${n.key}`"
          :disabled="locked"
        />
      </FormField>
    </fieldset>

    <FormField label="備註">
      <input v-model="form.note" type="text" name="note" />
    </FormField>
    <p v-if="errors['']" class="err" role="alert">{{ errors[''] }}</p>
    <div class="actions">
      <Button v-if="mode === 'posted' && entry?.id" variant="secondary" data-testid="void-open" @click="confirmVoid = true">作廢</Button>
      <Button variant="secondary" @click="emit('cancel')">取消</Button>
      <Button type="submit" :disabled="saving">儲存</Button>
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
}
.nutrients legend {
  padding: 0;
  margin-bottom: 8px;
  font-size: 14px;
  font-weight: 600;
}
.lock {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin: 0;
  font-size: 14px;
  color: var(--text-muted);
}
.confirm-text {
  margin: 0 0 16px;
  line-height: 1.6;
}
.err {
  margin: 0;
  color: var(--danger);
  font-size: 13px;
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
