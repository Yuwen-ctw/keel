<script setup lang="ts">
defineProps<{ label: string; error?: string }>()
</script>

<template>
  <div class="ff">
    <label class="lab">
      <span class="lbl">{{ label }}</span>
      <slot />
    </label>
    <p v-if="error" class="err" role="alert">{{ error }}</p>
  </div>
</template>

<style scoped>
.ff {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.lab {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.lbl {
  font-size: var(--fs-body-sm);
  font-weight: 600;
}
.lab :deep(input),
.lab :deep(select),
.lab :deep(textarea) {
  width: 100%;
}
.lab :deep(textarea) {
  min-height: 96px;
  padding: 10px 12px;
}
.err {
  color: var(--danger);
  font-size: var(--fs-md);
  margin: 0;
}
</style>
