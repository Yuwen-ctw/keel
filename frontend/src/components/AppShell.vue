<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { draftSummary, refreshDraftSummary } from '../lib/draftSummary'
import { clearNotice } from '../lib/notice'
import NoticeBar from './NoticeBar.vue'
import ReapplyPrompt from './ReapplyPrompt.vue'
import TabBar from './TabBar.vue'

const route = useRoute()
const draftCount = computed(() => draftSummary.value?.count ?? 0)

// 進入時與每次切換分頁都重新讀取；確認／捨棄草稿後由各畫面呼叫 refreshDraftSummary()
onMounted(refreshDraftSummary)
// 換頁時清掉上一頁的全域錯誤提示
watch(
  () => route.path,
  () => {
    clearNotice()
    void refreshDraftSummary()
  },
)
</script>

<template>
  <div class="shell">
    <NoticeBar />
    <p class="currency-note" data-testid="currency-note">金額單位：新台幣（美元另標 US$）</p>
    <main class="content">
      <slot />
    </main>
    <TabBar :draft-count="draftCount" />
    <ReapplyPrompt />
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
.currency-note {
  margin: 0;
  padding: 6px var(--space-4, 16px) 0;
  text-align: right;
  font-size: var(--fs-xs);
  color: var(--text-muted);
}
.content {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
}
</style>
