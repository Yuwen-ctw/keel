<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'

defineProps<{ draftCount: number }>()

const route = useRoute()

const tabs = [
  { key: 'chat', label: '對話', to: '/chat', icon: 'M4 5h16v11H9l-5 4z' },
  { key: 'review', label: '待審核', to: '/review', icon: 'M9 6h11M9 12h11M9 18h11M4 6h.01M4 12h.01M4 18h.01' },
  { key: 'overview', label: '總覽', to: '/overview', icon: 'M4 20V10M10 20V4M16 20v-7M22 20H2' },
  { key: 'records', label: '紀錄', to: '/records', icon: 'M5 4h14v16H5zM9 9h6M9 13h6M9 17h3' },
  { key: 'reports', label: '報表', to: '/reports', icon: 'M4 4h16v16H4zM4 10h16M10 4v16' },
  {
    key: 'settings',
    label: '設定',
    to: '/settings',
    icon: 'M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M5 19l2-2M17 7l2-2',
  },
]

const currentKey = computed(() => {
  const first = route.path.split('/')[1]
  // 投資、預算明細頁都從總覽進入
  if (first === 'investments' || first === 'budgets') return 'overview'
  return tabs.find((t) => t.key === first)?.key ?? null
})
</script>

<template>
  <nav class="tabbar" aria-label="主選單">
    <router-link
      v-for="t in tabs"
      :key="t.key"
      :to="t.to"
      class="tab"
      :class="{ active: currentKey === t.key }"
      :aria-current="currentKey === t.key ? 'page' : undefined"
    >
      <span class="icon">
        <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path :d="t.icon" />
        </svg>
        <span v-if="t.key === 'review' && draftCount > 0" class="badge" data-testid="review-badge">{{ draftCount }}</span>
      </span>
      <span class="label">{{ t.label }}</span>
    </router-link>
  </nav>
</template>

<style scoped>
.tabbar {
  display: grid;
  grid-template-columns: repeat(6, minmax(0, 1fr));
  border-top: 1px solid var(--border);
  background: var(--bg);
  padding: 6px 0 calc(18px + env(safe-area-inset-bottom, 0px));
}
.tab {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 2px;
  min-height: var(--tap);
  font-size: var(--fs-xs);
  color: var(--text-muted);
  text-decoration: none;
}
.tab.active {
  color: var(--accent);
  font-weight: 600;
}
/* 徽章疊在圖示右上角，不佔標籤寬度：字級放大後「待審核」加上兩位數徽章也不會擠到換行 */
.icon {
  position: relative;
  display: flex;
}
.label {
  white-space: nowrap;
}
.badge {
  position: absolute;
  top: -6px;
  left: 14px;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: var(--radius-pill);
  background: var(--accent);
  color: var(--on-accent);
  font-size: var(--fs-xs);
  font-weight: 600;
  line-height: 18px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}
</style>
