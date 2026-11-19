<script setup lang="ts">
// outlined：白底加邊框（對話中的草稿卡片）；預設為灰底頁面上的白色區塊（總覽）
withDefaults(defineProps<{ outlined?: boolean; as?: string }>(), { outlined: false, as: 'section' })
</script>

<template>
  <component :is="as" class="card" :class="{ outlined }">
    <slot />
  </component>
</template>

<style scoped>
.card {
  background: var(--bg);
  border-radius: var(--radius-card);
  padding: 16px 18px;
}
.card.outlined {
  border: 1px solid var(--border);
  border-radius: var(--radius-card-sm);
  padding: 14px;
}
</style>
