<script setup lang="ts">
import { computed, watchEffect } from 'vue'
import { getFood, type Food } from '../lib/diet'
import { foodCreateDetail, foodUpdateDiff, type DetailLine, type FoodNameOf, type SettingsOp } from '../lib/settingsOps'

// cache 由卡片持有：收合再展開時不重新讀取目前值（null 表示讀取失敗）
const props = defineProps<{ op: SettingsOp; status: string; foodName: FoodNameOf; cache: Map<string, Food | null> }>()

// food_update 且仍是草稿時讀取目前值以比對；失敗、已套用、已捨棄時只列新值
const needsCurrent = computed(() => props.op.op === 'food_update' && props.status === 'draft' && !!props.op.id)
const loading = computed(() => needsCurrent.value && !props.cache.has(props.op.id!))
const current = computed(() => (needsCurrent.value ? (props.cache.get(props.op.id!) ?? null) : null))

watchEffect(() => {
  if (!needsCurrent.value) return
  const id = props.op.id!
  if (props.cache.has(id)) return
  getFood(id)
    .then((f) => props.cache.set(id, f))
    .catch(() => props.cache.set(id, null))
})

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
  font-size: var(--fs-md);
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
