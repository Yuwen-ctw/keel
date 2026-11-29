<script setup lang="ts">
import Icon from './Icon.vue'
import { computed } from 'vue'
import { useRoute } from 'vue-router'

defineProps<{ draftCount: number }>()

const route = useRoute()

const tabs = [
  { key: 'chat', label: '對話', to: '/chat', icon: 'chat' as const },
  { key: 'review', label: '待審核', to: '/review', icon: 'review' as const },
  { key: 'overview', label: '總覽', to: '/overview', icon: 'overview' as const },
  { key: 'records', label: '紀錄', to: '/records', icon: 'records' as const },
  { key: 'reports', label: '報表', to: '/reports', icon: 'reports' as const },
  {
    key: 'settings',
    label: '設定',
    to: '/settings',
    icon: 'settings' as const,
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
        <Icon :name="t.icon" />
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
  left: calc(var(--icon-md) - 8px);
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
