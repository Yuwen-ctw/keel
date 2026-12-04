<script setup lang="ts">
import { computed } from 'vue'
import { axisLabel, niceMax } from '../../lib/chartScale'
import { formatMoney } from '../../lib/money'

export interface Bar {
  key: string
  label: string
  value: number
}
// selected 為 null 表示選取整段：全部長條為主色
const props = defineProps<{ bars: Bar[]; selected: string | null; caption?: string }>()
const emit = defineEmits<{ pick: [key: string] }>()

const W = 320
const H = 132
const LEFT = 40 // 左側 Y 軸刻度文字的寬度（放得下「12.5萬」）
const AXIS = 16 // 底部刻度文字的高度
const PAD = 6 // 上限刻度上方留白，避免文字被切
const PLOT = H - AXIS - PAD

const top = computed(() => niceMax(Math.max(0, ...props.bars.map((b) => b.value))))
const yOf = (v: number) => H - AXIS - (top.value > 0 ? (PLOT * v) / top.value : 0)

const grid = computed(() => {
  const t = top.value
  return (t > 0 ? [0, t / 2, t] : [0]).map((v, i) => ({ v, y: yOf(v), dashed: i > 0, text: axisLabel(v) }))
})

const layout = computed(() => {
  const n = props.bars.length || 1
  const slot = (W - LEFT) / n
  // 刻度：12 根以內全部顯示，否則只顯示 1、5、10、15…；選取中的一定顯示，並隱藏它相鄰的一般刻度避免重疊
  const sel = props.bars.findIndex((b) => b.key === props.selected)
  const showLabel = (i: number, on: boolean) => {
    if (on || n <= 12) return true
    if (sel >= 0 && Math.abs(i - sel) === 1) return false
    return i === 0 || (i + 1) % 5 === 0
  }
  return props.bars.map((b, i) => {
    const picked = b.key === props.selected
    const h = b.value > 0 ? H - AXIS - yOf(b.value) : 0
    const x0 = LEFT + i * slot
    return {
      ...b,
      x: x0 + slot * 0.15,
      w: slot * 0.7,
      hitX: x0,
      hitW: slot,
      cx: x0 + slot / 2,
      y: H - AXIS - h,
      h,
      picked,
      on: picked || props.selected === null,
      showLabel: showLabel(i, picked),
      aria: `${b.label} ${formatMoney(String(b.value))}`,
    }
  })
})
</script>

<template>
  <svg class="chart" :viewBox="`0 0 ${W} ${H}`" role="group" :aria-label="caption">
    <g v-for="g in grid" :key="g.v">
      <line class="grid" :x1="LEFT" :x2="W" :y1="g.y" :y2="g.y" :stroke-dasharray="g.dashed ? '3 3' : undefined" />
      <text class="ytick" :x="LEFT - 4" :y="g.y + 3" text-anchor="end">{{ g.text }}</text>
    </g>
    <g v-for="b in layout" :key="b.key">
      <rect v-if="b.picked" class="sel" :x="b.hitX" :y="PAD" :width="b.hitW" :height="H - AXIS - PAD" rx="2" />
      <rect class="bar" :class="{ on: b.on }" :x="b.x" :y="b.y" :width="b.w" :height="b.h" rx="2" />
      <rect
        class="hit"
        :x="b.hitX"
        y="0"
        :width="b.hitW"
        :height="H"
        tabindex="0"
        role="button"
        :aria-label="b.aria"
        :aria-pressed="b.picked ? 'true' : 'false'"
        @click="emit('pick', b.key)"
        @keydown.enter="emit('pick', b.key)"
        @keydown.space.prevent="emit('pick', b.key)"
      />
      <text v-if="b.showLabel" :x="b.cx" :y="H - 4" text-anchor="middle" class="tick" :class="{ on: b.picked }">{{ b.label }}</text>
    </g>
  </svg>
</template>

<style scoped>
.chart { width: 100%; height: auto; display: block; }
.grid { stroke: var(--border-strong); stroke-width: 1; }
.ytick { font-size: var(--fs-2xs); fill: var(--text-muted); font-variant-numeric: tabular-nums; }
.sel { fill: color-mix(in srgb, var(--accent) 12%, var(--bg)); }
.bar { fill: color-mix(in srgb, var(--accent) 35%, var(--bg)); }
.bar.on { fill: var(--accent); }
.hit { fill: transparent; cursor: pointer; }
.hit:focus { outline: none; }
.hit:focus-visible { stroke: var(--accent); stroke-width: 1; }
.tick { font-size: var(--fs-2xs); fill: var(--text-muted); }
.tick.on { font-weight: 700; fill: var(--accent); }
</style>
