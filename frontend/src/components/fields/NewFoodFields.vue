<script setup lang="ts">
import { NUTRIENTS, type NutrientKey, type Nutrients } from '../../lib/diet'
import type { DietNewFood } from '../../lib/events'
import { catalogCtx } from '../../lib/items/ctx'
import { newFoodDef } from '../../lib/items/diet'
import ItemField from '../ItemField.vue'
import { useOriginal } from './useFieldModel'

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

// 原值比對：以新食品定義的欄位文字比較（基準量的文字含單位，數量與單位各自只換自己的值比較）
type Food = DietNewFood['food']
const ctx = catalogCtx({})
const { mark, restore } = useOriginal({
  value: () => props.modelValue,
  original: () => props.original,
  set: (patch) => emit('update:modelValue', { ...props.modelValue, ...patch }),
  def: () => newFoodDef,
  ctx: () => ctx,
})
// 還原內容：只把食品的這個鍵（或這一項營養素）設回原值
function foodPatch(key: keyof Food): Partial<DietNewFood> | undefined {
  const o = props.original?.food
  return o ? { food: { ...props.modelValue.food, [key]: o[key] } } : undefined
}
function nutrientPatch(key: NutrientKey): Partial<DietNewFood> | undefined {
  const o = props.original?.food
  if (!o) return undefined
  return { food: { ...props.modelValue.food, nutrients: { ...props.modelValue.food.nutrients, [key]: o.nutrients?.[key] } as Nutrients } }
}
</script>

<template>
  <div class="form">
    <ItemField label="名稱" :error="err('name')" :original="mark('name', foodPatch('name'))" :disabled="disabled" @restore="restore('name', foodPatch('name'))">
      <input :value="modelValue.food.name" type="text" name="name" :disabled="disabled" :aria-invalid="!!err('name')" @input="setFood({ name: val($event) })" />
    </ItemField>
    <ItemField label="品牌" :error="err('brand')" :original="mark('brand', foodPatch('brand'))" :disabled="disabled" @restore="restore('brand', foodPatch('brand'))">
      <input :value="modelValue.food.brand" type="text" name="brand" :disabled="disabled" @input="setFood({ brand: val($event) })" />
    </ItemField>
    <div class="pair">
      <ItemField
        label="基準量"
        :error="err('base_amount')"
        :original="mark('base', foodPatch('base_amount'))"
        :disabled="disabled"
        @restore="restore('base', foodPatch('base_amount'))"
      >
        <input
          :value="modelValue.food.base_amount ?? ''"
          type="text"
          inputmode="decimal"
          name="base_amount"
          :disabled="disabled"
          :aria-invalid="!!err('base_amount')"
          @input="setFood({ base_amount: val($event) })"
        />
      </ItemField>
      <ItemField
        label="基準單位"
        :error="err('base_unit')"
        :original="mark('base', foodPatch('base_unit'))"
        :disabled="disabled"
        @restore="restore('base', foodPatch('base_unit'))"
      >
        <input
          :value="modelValue.food.base_unit ?? ''"
          type="text"
          name="base_unit"
          :disabled="disabled"
          :aria-invalid="!!err('base_unit')"
          @input="setFood({ base_unit: val($event) })"
        />
      </ItemField>
    </div>
    <fieldset class="nutrients">
      <legend>營養素</legend>
      <ItemField
        v-for="n in NUTRIENTS"
        :key="n.key"
        :label="`${n.label}（${n.unit}）`"
        :error="err(n.key)"
        :original="mark(n.key, nutrientPatch(n.key))"
        :disabled="disabled"
        @restore="restore(n.key, nutrientPatch(n.key))"
      >
        <input
          :value="modelValue.food.nutrients?.[n.key] ?? ''"
          type="text"
          inputmode="decimal"
          :name="`nutrient_${n.key}`"
          :disabled="disabled"
          @input="setNutrient(n.key, val($event))"
        />
      </ItemField>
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
