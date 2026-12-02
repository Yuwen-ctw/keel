<script setup lang="ts">
// 全 App 共用圖示：統一 24×24 線條圖示，尺寸以 rem 定義（--icon-*），隨字體大小縮放
const PATHS = {
  menu: ['M4 6h16M4 12h16M4 18h16'],
  info: ['M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0', 'M12 11v5M12 8h.01'],
  plus: ['M12 5v14M5 12h14'],
  close: ['M6 6l12 12M18 6L6 18'],
  back: ['M15 5l-7 7 7 7'],
  forward: ['M9 5l7 7-7 7'],
  down: ['M5 9l7 7 7-7'],
  check: ['M5 12l5 5 9-10'],
  copy: ['M9 9h11v11H9z', 'M5 15H4V4h11v1'],
  camera: ['M4 8h3l2-3h6l2 3h3v11H4z', 'M15.5 13a3.5 3.5 0 1 1-7 0 3.5 3.5 0 0 1 7 0'],
  sparkle: ['M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z', 'M19 16l.7 2.3L22 19l-2.3.7L19 22l-.7-2.3L16 19l2.3-.7z'],
  swap: ['M17 2l4 4-4 4', 'M3 11v-1a4 4 0 0 1 4-4h14', 'M7 22l-4-4 4-4', 'M21 13v1a4 4 0 0 1-4 4H3'],
  trash: ['M3 6h18', 'M8 6V4h8v2', 'M19 6l-1 14H6L5 6', 'M10 11v6', 'M14 11v6'],
  chat: ['M4 5h16v11H9l-5 4z'],
  review: ['M9 6h11M9 12h11M9 18h11M4 6h.01M4 12h.01M4 18h.01'],
  overview: ['M4 20V10M10 20V4M16 20v-7M22 20H2'],
  records: ['M5 4h14v16H5zM9 9h6M9 13h6M9 17h3'],
  reports: ['M4 4h16v16H4zM4 10h16M10 4v16'],
  drag: ['M9 6h.01M9 12h.01M9 18h.01M15 6h.01M15 12h.01M15 18h.01'],
  settings: ['M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M5 19l2-2M17 7l2-2'],
} satisfies Record<string, string[]>

export type IconName = keyof typeof PATHS

const props = withDefaults(defineProps<{ name: IconName; size?: 'sm' | 'md' | 'lg' }>(), { size: 'md' })
</script>

<template>
  <svg
    class="icon-svg"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="2"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
    :style="{ width: `var(--icon-${props.size})`, height: `var(--icon-${props.size})` }"
  >
    <path v-for="d in PATHS[props.name]" :key="d" :d="d" />
  </svg>
</template>

<style scoped>
.icon-svg {
  flex: none;
  display: block;
}
</style>
