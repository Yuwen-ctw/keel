<script setup lang="ts">
// 欄位外框：標籤、錯誤，以及與原值的比對。
// original.changed 時外框黃底，下方顯示「原本：X」與「還原」；group 用於一組核取方塊（fieldset／legend）
defineProps<{
  label: string
  error?: string
  original?: { text: string; changed: boolean }
  disabled?: boolean
  group?: boolean
}>()
defineEmits<{ restore: [] }>()
</script>

<template>
  <div class="ff" :class="{ changed: original?.changed }">
    <fieldset v-if="group" class="lab grp">
      <legend class="lbl">{{ label }}</legend>
      <slot />
    </fieldset>
    <label v-else class="lab">
      <span class="lbl">{{ label }}</span>
      <slot />
    </label>
    <p v-if="error" class="err" role="alert">{{ error }}</p>
    <p v-if="original?.changed" class="orig">
      <span class="orig-text">原本：{{ original.text }}</span>
      <button type="button" class="restore" :disabled="disabled" @click="$emit('restore')">還原</button>
    </p>
  </div>
</template>

<style scoped>
.ff {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.ff.changed {
  margin: -6px -8px;
  padding: 6px 8px;
  border-radius: var(--radius-input);
  background: var(--warn-bg);
}
.lab {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.grp {
  border: 0;
  padding: 0;
  margin: 0;
  min-width: 0;
}
.grp > .lbl {
  padding: 0;
  margin-bottom: 4px;
}
.lbl {
  font-size: var(--fs-body-sm);
  font-weight: 600;
}
label.lab :deep(input),
label.lab :deep(select),
label.lab :deep(textarea) {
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
.orig {
  display: flex;
  align-items: baseline;
  gap: 10px;
  margin: 0;
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.orig-text {
  min-width: 0;
  overflow-wrap: anywhere;
}
.restore {
  flex: none;
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  cursor: pointer;
}
.restore:disabled {
  color: var(--text-muted);
  cursor: default;
}
</style>
