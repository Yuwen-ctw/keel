<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { api } from '../lib/api'
import { defaultTemplateName, nextPeriod, type Finance } from '../lib/financeLines'
import { useFinanceDisplay } from '../lib/financeDisplay'
import { useFormErrors } from '../lib/formErrors'
import { showNotice } from '../lib/notice'
import type { EventDoc } from '../lib/events'
import Button from './Button.vue'
import FormField from './FormField.vue'
import Sheet from './Sheet.vue'

const props = defineProps<{ modelValue: boolean; event: EventDoc<Record<string, unknown>> }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; saved: [template: unknown] }>()

const { lineDescription } = useFinanceDisplay()
const form = useFormErrors(['name', 'every_months', 'day_of_month', 'next_on', 'from_event_id', 'payload'])
const f = reactive({ name: '', every: 1, day: 1, next: '' })
// 使用者手動改過下次日期後，就不再依每幾個月與每月幾號重算
const nextTouched = ref(false)

function recompute() {
  if (nextTouched.value) return
  const every = Number(f.every)
  const day = Number(f.day)
  if (Number.isInteger(every) && every >= 1 && Number.isInteger(day) && day >= 1 && day <= 31)
    f.next = nextPeriod(day, every, props.event.occurred_on)
}

function init() {
  const fin = (props.event.payload?.finance ?? {}) as Finance
  f.name = defaultTemplateName(props.event.note ?? '', fin, (ref) => lineDescription(fin, ref))
  f.every = 1
  f.day = Number(props.event.occurred_on.slice(8, 10))
  nextTouched.value = false
  f.next = nextPeriod(f.day, f.every, props.event.occurred_on)
  form.clear()
}
watch(
  () => props.modelValue,
  (open) => {
    if (open) init()
  },
  { immediate: true },
)
watch(() => [f.every, f.day], recompute)

async function submit() {
  let created: unknown
  const ok = await form.run(async () => {
    created = await api('POST', '/v1/recurring', {
      from_event_id: props.event.id,
      name: f.name,
      every_months: Number(f.every),
      day_of_month: Number(f.day),
      next_on: f.next,
    })
  })
  if (!ok) return
  showNotice('已存成範本')
  emit('saved', created)
  emit('update:modelValue', false)
}
</script>

<template>
  <Sheet :model-value="modelValue" title="存成範本" @update:model-value="emit('update:modelValue', $event)">
    <form class="form" novalidate @submit.prevent="submit">
      <p v-if="form.general.value" class="err" role="alert">{{ form.general.value }}</p>
      <FormField label="名稱" :error="form.errors.name"><input v-model="f.name" name="name" type="text" maxlength="50" /></FormField>
      <FormField label="每幾個月" :error="form.errors.every_months">
        <input v-model.number="f.every" name="every_months" type="number" min="1" max="12" inputmode="numeric" />
      </FormField>
      <FormField label="每月幾號" :error="form.errors.day_of_month">
        <input v-model.number="f.day" name="day_of_month" type="number" min="1" max="31" inputmode="numeric" />
      </FormField>
      <FormField label="下次日期" :error="form.errors.next_on">
        <input v-model="f.next" name="next_on" type="date" @input="nextTouched = true" />
      </FormField>
      <Button type="submit" variant="primary" block :disabled="form.busy.value">存成範本</Button>
    </form>
  </Sheet>
</template>

<style scoped>
.form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.err {
  color: var(--danger);
  font-size: 13px;
}
</style>
