<script setup lang="ts">
import { NUTRIENTS, type NutrientKey, type Nutrients } from '../../lib/diet'
import type { DietNewFood } from '../../lib/events'
import FormField from '../FormField.vue'

// 飲食草稿中新食品的受控欄位區：名稱、品牌、基準量、營養素與「加入食品資料庫」
const props = defineProps<{
  modelValue: DietNewFood
  errors?: Record<string, string>
  disabled?: boolean
  original?: Partial<DietNewFood>
}>()
const emit = defineEmits<{ 'update:modelValue': [DietNewFood] }>()

const err = (k: string) => props.errors?.[k]
const val = (e: Event) => (e.target as HTMLInputElement).value

function setFood(patch: Partial<DietNewFood['food']>) {
  emit('update:modelValue', { ...props.modelValue, food: { ...props.modelValue.food, ...patch } })
}
function setNutrient(key: NutrientKey, v: string) {
  setFood({ nutrients: { ...props.modelValue.food.nutrients, [key]: v } as Nutrients })
}
function setSave(e: Event) {
  emit('update:modelValue', { ...props.modelValue, save: (e.target as HTMLInputElement).checked })
}
</script>

<template>
  <div class="form">
    <FormField label="名稱" :error="err('name')">
      <input :value="modelValue.food.name" type="text" name="name" :disabled="disabled" :aria-invalid="!!err('name')" @input="setFood({ name: val($event) })" />
    </FormField>
    <FormField label="品牌" :error="err('brand')">
      <input :value="modelValue.food.brand" type="text" name="brand" :disabled="disabled" @input="setFood({ brand: val($event) })" />
    </FormField>
    <div class="pair">
      <FormField label="基準量" :error="err('base_amount')">
        <input
          :value="modelValue.food.base_amount ?? ''"
          type="text"
          inputmode="decimal"
          name="base_amount"
          :disabled="disabled"
          :aria-invalid="!!err('base_amount')"
          @input="setFood({ base_amount: val($event) })"
        />
      </FormField>
      <FormField label="基準單位" :error="err('base_unit')">
        <input
          :value="modelValue.food.base_unit ?? ''"
          type="text"
          name="base_unit"
          :disabled="disabled"
          :aria-invalid="!!err('base_unit')"
          @input="setFood({ base_unit: val($event) })"
        />
      </FormField>
    </div>
    <fieldset class="nutrients">
      <legend>營養素</legend>
      <FormField v-for="n in NUTRIENTS" :key="n.key" :label="`${n.label}（${n.unit}）`" :error="err(n.key)">
        <input
          :value="modelValue.food.nutrients?.[n.key] ?? ''"
          type="text"
          inputmode="decimal"
          :name="`nutrient_${n.key}`"
          :disabled="disabled"
          @input="setNutrient(n.key, val($event))"
        />
      </FormField>
    </fieldset>
    <label class="check">
      <input type="checkbox" name="save" :checked="modelValue.save" :disabled="disabled" @change="setSave" />
      <span>加入食品資料庫</span>
    </label>
  </div>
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
  min-width: 0;
}
.nutrients legend {
  padding: 0;
  margin-bottom: 8px;
  font-size: var(--fs-body-sm);
  font-weight: 600;
}
.check {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: var(--tap);
}
input[type='text'] {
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
