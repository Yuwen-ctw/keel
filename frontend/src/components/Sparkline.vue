<script setup lang="ts">
import { computed } from 'vue'
import { formatMoney } from '../lib/money'

// 值是後端字串；只在繪圖座標換算時轉成 Number，顯示的金額一律走 formatMoney。
const props = defineProps<{ points: { date: string; value: string }[] }>()

const W = 320
const H = 56
const PAD = 4

const coords = computed(() => {
  const n = props.points.length
  const vals = props.points.map((p) => Number(p.value))
  const min = Math.min(...vals)
  const max = Math.max(...vals)
  const span = max - min
  return vals
    .map((v, i) => {
      const x = (i / (n - 1)) * W
      const y = span === 0 ? H / 2 : PAD + (1 - (v - min) / span) * (H - PAD * 2)
      return `${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' ')
})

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
    <polyline
      :points="coords"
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
