<script setup lang="ts">
import { computed, watch } from 'vue'
import { NUTRIENTS, formatNutrient, getFood } from '../../lib/diet'
import { useResource } from '../../lib/useResource'

const props = defineProps<{ id: string }>()
const food = useResource(() => getFood(props.id))
// 後端的俗名是逗號分隔字串
const aliases = computed(() =>
  (food.data.value?.aliases ?? '')
    .split(',')
    .map((a) => a.trim())
    .filter((a) => a),
)
watch(() => props.id, () => void food.reload())
</script>

<template>
  <div class="st-page">
    <p v-if="food.error.value" class="st-err" role="alert">
      {{ food.error.value.message }}
      <button type="button" class="st-link" @click="food.reload()">重試</button>
    </p>
    <p v-else-if="!food.data.value" class="st-muted">載入中…</p>
    <template v-else>
      <h1 class="tv-name">{{ food.data.value.name }}</h1>
      <dl class="tv-meta">
        <template v-if="aliases.length">
          <dt>俗名</dt>
          <dd>{{ aliases.join('、') }}</dd>
        </template>
        <template v-if="food.data.value.category">
          <dt>分類</dt>
          <dd>{{ food.data.value.category }}</dd>
        </template>
        <template v-if="food.data.value.description">
          <dt>描述</dt>
          <dd>{{ food.data.value.description }}</dd>
        </template>
      </dl>
      <section class="st-section" aria-label="營養素">
        <h2 class="tv-title">營養素（每 100 g）</h2>
        <div v-for="n in NUTRIENTS" :key="n.key" class="tv-nut">
          <span>{{ n.label }}</span>
          <span>{{ formatNutrient(food.data.value.nutrients[n.key]) }} {{ n.unit }}</span>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.tv-name {
  font-size: var(--fs-xl);
  font-weight: 700;
}
.tv-meta {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 4px 12px;
  margin: 0;
}
.tv-meta dt {
  color: var(--text-muted, inherit);
}
.tv-meta dd {
  margin: 0;
}
.tv-title {
  font-size: var(--fs-body);
  font-weight: 700;
}
.tv-nut {
  display: flex;
  justify-content: space-between;
  gap: 8px;
}
</style>
