<script setup lang="ts">
import { NUTRIENTS, formatNutrient, type Nutrients } from '../lib/diet'

defineProps<{ nutrients: Nutrients }>()
</script>

<template>
  <dl class="ng">
    <template v-for="n in NUTRIENTS" :key="n.key">
      <dt>{{ n.label }}</dt>
      <dd>{{ formatNutrient(nutrients[n.key]) }} {{ n.unit }}</dd>
    </template>
  </dl>
</template>

<style scoped>
.ng {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 2px 16px;
  margin: 4px 0 0;
  font-size: var(--fs-body-sm);
}
.ng dt {
  color: var(--text-muted);
}
.ng dd {
  margin: 0;
  text-align: right;
}
</style>
