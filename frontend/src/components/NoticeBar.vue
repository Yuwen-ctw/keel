<script setup lang="ts">
import Icon from './Icon.vue'
import { clearNotice, notice } from '../lib/notice'
</script>

<template>
  <div v-if="notice" class="notice" role="alert">
    <span class="msg">{{ notice }}</span>
    <button type="button" class="close" aria-label="關閉提示" @click="clearNotice">
      <Icon name="close" size="sm" />
    </button>
  </div>
</template>

<style scoped>
.notice {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 4px 4px 16px;
  background: var(--warn-bg);
  color: var(--warn-text);
  font-size: var(--fs-body-sm);
}
.msg {
  flex: 1;
  padding: 8px 0;
}
.close {
  width: var(--tap);
  height: var(--tap);
  border: 0;
  background: transparent;
  color: inherit;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 0;
}
</style>
