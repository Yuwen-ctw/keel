<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { draftSummary, refreshDraftSummary } from '../lib/draftSummary'
import NoticeBar from './NoticeBar.vue'
import TabBar from './TabBar.vue'

const route = useRoute()
const draftCount = computed(() => draftSummary.value?.count ?? 0)

// 進入時與每次切換分頁都重新讀取；確認／捨棄草稿後由各畫面呼叫 refreshDraftSummary()
onMounted(refreshDraftSummary)
watch(() => route.path, refreshDraftSummary)
</script>

<template>
  <div class="shell">
    <NoticeBar />
    <main class="content">
      <slot />
    </main>
    <TabBar :draft-count="draftCount" />
  </div>
</template>

<style scoped>
.shell {
  display: flex;
  flex-direction: column;
  height: 100dvh;
  max-width: var(--content-max);
  margin: 0 auto;
  background: var(--bg);
  box-shadow: 0 0 0 1px var(--border);
}
.content {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
}
</style>
