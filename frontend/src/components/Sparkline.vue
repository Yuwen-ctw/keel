<script setup lang="ts">
import { computed } from 'vue'
import { formatMoney } from '../lib/money'

// 值是後端字串；只在繪圖座標換算時轉成 Number，顯示的金額一律走 formatMoney。
// boundary：歷史快照分界日；落在走勢範圍內時，以垂直線標出，分界日（含）以前的線段畫成虛線。
const props = defineProps<{ points: { date: string; value: string }[]; boundary?: string }>()

const W = 320
const H = 56
const PAD = 4

const xy = computed(() => {
  const n = props.points.length
  const vals = props.points.map((p) => Number(p.value))
  const min = Math.min(...vals)
  const max = Math.max(...vals)
  const span = max - min
  return vals.map((v, i) => ({
    x: (i / (n - 1)) * W,
    y: span === 0 ? H / 2 : PAD + (1 - (v - min) / span) * (H - PAD * 2),
  }))
})

const fmt = (c: { x: number; y: number }[]) => c.map((p) => `${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ')

// 分界點：最後一個日期 <= 分界日的點；分界日不在範圍內則為 -1
const boundaryIdx = computed(() => {
  const b = props.boundary
  const pts = props.points
  if (!b || pts.length < 2 || b < pts[0].date || b > pts[pts.length - 1].date) return -1
  let k = 0
  pts.forEach((p, i) => { if (p.date <= b) k = i })
  return k
})

const snapshotLine = computed(() => (boundaryIdx.value >= 1 ? fmt(xy.value.slice(0, boundaryIdx.value + 1)) : ''))
const computedLine = computed(() => (boundaryIdx.value >= 0 ? fmt(xy.value.slice(boundaryIdx.value)) : fmt(xy.value)))
const boundaryX = computed(() => (boundaryIdx.value >= 0 ? xy.value[boundaryIdx.value].x : 0))

const label = computed(() => {
  const first = props.points[0]
  const last = props.points[props.points.length - 1]
  return `淨值走勢：${first.date} ${formatMoney(first.value)}，${last.date} ${formatMoney(last.value)}`
})
</script>

<template>
  <svg
    v-if="points.length >= 2"
    class="spark"
    :viewBox="`0 0 ${W} ${H}`"
    preserveAspectRatio="none"
    role="img"
    :aria-label="label"
  >
    <line
      v-if="boundaryIdx >= 0"
      :x1="boundaryX"
      :x2="boundaryX"
      y1="0"
      :y2="H"
      stroke="var(--text-muted)"
      stroke-width="1"
      stroke-dasharray="2 3"
      vector-effect="non-scaling-stroke"
    />
    <polyline
      v-if="snapshotLine"
      :points="snapshotLine"
      fill="none"
      stroke="var(--accent)"
      stroke-width="2"
      stroke-dasharray="4 3"
      stroke-linecap="round"
      stroke-linejoin="round"
      vector-effect="non-scaling-stroke"
    />
    <polyline
      :points="computedLine"
      fill="none"
      stroke="var(--accent)"
      stroke-width="2"
      stroke-linecap="round"
      stroke-linejoin="round"
      vector-effect="non-scaling-stroke"
    />
  </svg>
</template>

<style scoped>
.spark {
  width: 100%;
  height: 56px;
  display: block;
}
</style>
