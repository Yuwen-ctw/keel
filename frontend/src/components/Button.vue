<script setup lang="ts">
withDefaults(
  defineProps<{
    variant?: 'primary' | 'secondary' | 'danger'
    block?: boolean
    type?: 'button' | 'submit'
  }>(),
  { variant: 'primary', block: false, type: 'button' },
)
</script>

<template>
  <button :type="type" class="btn" :class="[variant, { block }]">
    <slot />
  </button>
</template>

<style scoped>
.btn {
  min-height: var(--tap);
  height: var(--tap);
  padding: 0 14px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-control);
  background: var(--bg);
  color: var(--text);
  font-weight: 500;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  white-space: nowrap;
}
.btn.block {
  flex: 1;
  width: 100%;
}
.primary {
  border-color: transparent;
  background: var(--accent);
  color: var(--on-accent);
  font-weight: 600;
}
.primary:hover:not(:disabled) {
  background: var(--accent-strong);
}
.danger {
  color: var(--danger);
}
.danger:hover:not(:disabled) {
  background: var(--danger-soft);
}
.secondary:hover:not(:disabled) {
  background: var(--bg-subtle);
}
.btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
</style>
