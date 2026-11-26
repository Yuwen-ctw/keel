<script setup lang="ts">
import Sheet from './Sheet.vue'

defineProps<{ modelValue: boolean; models: string[]; current: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; select: [model: string] }>()

function pick(name: string) {
  emit('select', name)
  emit('update:modelValue', false)
}
</script>

<template>
  <Sheet :model-value="modelValue" title="選擇模型" @update:model-value="(v) => emit('update:modelValue', v)">
    <div class="list" role="radiogroup" aria-label="選擇模型">
      <button
        v-for="name in models"
        :key="name"
        type="button"
        class="row"
        :class="{ on: name === current }"
        role="radio"
        :aria-checked="name === current"
        @click="pick(name)"
      >
        <span class="name">{{ name }}</span>
        <span v-if="name === current" class="check" aria-hidden="true">✓</span>
      </button>
    </div>
    <p class="hint">只影響這個對話</p>
  </Sheet>
</template>

<style scoped>
.list {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.row {
  min-height: var(--tap);
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 12px;
  border: 0;
  border-radius: var(--radius-control);
  background: none;
  color: var(--text);
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.row.on {
  background: var(--accent-soft);
  color: var(--accent-strong);
  font-weight: 600;
}
.check {
  color: var(--accent);
}
.hint {
  margin: 12px 0 0;
  font-size: 12px;
  color: var(--text-muted);
}
</style>
