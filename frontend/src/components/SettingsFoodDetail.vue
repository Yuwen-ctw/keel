<script setup lang="ts">
import { computed, ref } from 'vue'
import { getFood, type Food } from '../lib/diet'
import { foodCreateDetail, foodUpdateDiff, type DetailLine, type FoodNameOf, type SettingsOp } from '../lib/settingsOps'

const props = defineProps<{ op: SettingsOp; status: string; foodName: FoodNameOf }>()

// food_update 且仍是草稿時讀取目前值以比對；失敗、已套用、已捨棄時只列新值
const needsCurrent = props.op.op === 'food_update' && props.status === 'draft' && !!props.op.id
const loading = ref(needsCurrent)
const current = ref<Food | null>(null)
if (needsCurrent) {
  getFood(props.op.id!)
    .then((f) => (current.value = f))
    .catch(() => (current.value = null))
    .finally(() => (loading.value = false))
}

const lines = computed<DetailLine[]>(() => {
  const food = props.op.food ?? {}
  return props.op.op === 'food_update'
    ? foodUpdateDiff(current.value, food, !!props.op.from_lookup, props.foodName)
    : foodCreateDetail(food, props.foodName)
})
</script>

<template>
  <p v-if="loading" class="muted" role="status" aria-live="polite">載入中…</p>
  <dl v-else class="detail">
    <div v-for="(l, i) in lines" :key="i + l.label" class="line">
      <dt>{{ l.label }}</dt>
      <dd>{{ l.value }}</dd>
    </div>
  </dl>
</template>

<style scoped>
.muted {
  margin: 0;
  color: var(--text-muted);
}
.detail {
  margin: 6px 0 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: 13px;
}
.line {
  display: flex;
  gap: 8px;
}
dt {
  flex: none;
  min-width: 5em;
  color: var(--text-muted);
}
dd {
  margin: 0;
  overflow-wrap: anywhere;
}
</style>
