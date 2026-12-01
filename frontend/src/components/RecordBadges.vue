<script setup lang="ts">
// 紀錄列的狀態標記：今天以後為「預排」，尚未確認的草稿為「待確認」
defineProps<{ upcoming: boolean; draft: boolean }>()
</script>

<template>
  <span v-if="upcoming || draft" class="badges">
    <span v-if="upcoming" class="badge upcoming" data-testid="badge-upcoming">預排</span>
    <span v-if="draft" class="badge draft" data-testid="badge-draft">待確認</span>
  </span>
</template>

<style scoped>
.badges {
  display: inline-flex;
  flex-shrink: 0;
  gap: 4px;
}
/* 顏色比照草稿卡的狀態標記（DraftCard .pill） */
.badge {
  padding: 0 6px;
  border-radius: var(--radius-tag);
  font-size: var(--fs-2xs);
  font-weight: 600;
  line-height: 1.6;
  white-space: nowrap;
}
.badge.upcoming {
  background: var(--accent-soft);
  color: var(--accent-strong);
}
.badge.draft {
  background: var(--warn-bg);
  color: var(--warn-text);
}
</style>
