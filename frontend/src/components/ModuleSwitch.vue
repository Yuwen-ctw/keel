<script setup lang="ts">
import { moduleTab, type ModuleTab } from '../lib/moduleTab'

const options: { key: ModuleTab; label: string }[] = [
  { key: 'finance', label: '財務' },
  { key: 'diet', label: '飲食' },
]
</script>

<template>
  <div class="module-switch" role="group" aria-label="模組">
    <button
      v-for="o in options"
      :key="o.key"
      type="button"
      class="chip tap"
      :aria-pressed="moduleTab === o.key"
      @click="moduleTab = o.key"
    >{{ o.label }}</button>
  </div>
</template>

<style scoped>
.module-switch { display: flex; gap: 8px; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.chip {
  padding: 0 16px;
  border: 1px solid var(--border-strong); border-radius: var(--radius-tag);
  background: var(--bg); color: var(--text); font: inherit; font-size: var(--fs-body-sm);
}
.chip[aria-pressed='true'] { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
</style>
