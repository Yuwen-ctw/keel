<script setup lang="ts">
import { computed } from 'vue'

export interface Bar {
  key: string
  label: string
  value: number
}
const props = defineProps<{ bars: Bar[]; caption?: string }>()
const emit = defineEmits<{ pick: [key: string] }>()

const W = 320
const H = 120
const AXIS = 16 // 底部刻度文字的高度

const layout = computed(() => {
  const n = props.bars.length || 1
  const slot = W / n
  const max = Math.max(0, ...props.bars.map((b) => b.value))
  const topKey = max > 0 ? props.bars.find((b) => b.value === max)?.key : undefined
  // 刻度：12 根以內全部顯示，否則只顯示 1、5、10、15…
  const showLabel = (i: number) => n <= 12 || i === 0 || (i + 1) % 5 === 0
  return props.bars.map((b, i) => {
    const h = max > 0 && b.value > 0 ? ((H - AXIS - 4) * b.value) / max : 0
    return {
      ...b,
      x: i * slot + slot * 0.15,
      w: slot * 0.7,
      hitX: i * slot,
      hitW: slot,
      cx: i * slot + slot / 2,
      y: H - AXIS - h,
      h,
      top: b.key === topKey,
      showLabel: showLabel(i),
    }
  })
})
</script>

<template>
  <svg class="chart" :viewBox="`0 0 ${W} ${H}`" role="img" :aria-label="caption">
    <line :x1="0" :x2="W" :y1="H - AXIS" :y2="H - AXIS" class="axis" />
    <g v-for="b in layout" :key="b.key">
      <rect class="bar" :class="{ top: b.top }" :x="b.x" :y="b.y" :width="b.w" :height="b.h" rx="2" />
      <rect
        class="hit"
        :x="b.hitX"
        y="0"
        :width="b.hitW"
        :height="H"
        tabindex="0"
        role="button"
        :aria-label="b.label"
        @click="emit('pick', b.key)"
        @keydown.enter="emit('pick', b.key)"
      />
      <text v-if="b.showLabel" :x="b.cx" :y="H - 4" text-anchor="middle" class="tick">{{ b.label }}</text>
    </g>
  </svg>
</template>

<style scoped>
.chart { width: 100%; height: auto; display: block; }
.axis { stroke: var(--border-strong); stroke-width: 1; }
.bar { fill: color-mix(in srgb, var(--accent) 35%, var(--bg)); }
.bar.top { fill: var(--accent); }
.hit { fill: transparent; cursor: pointer; }
.hit:focus { outline: none; }
.hit:focus-visible { stroke: var(--accent); stroke-width: 1; }
.tick { font-size: var(--fs-2xs); fill: var(--text-muted); }
</style>
