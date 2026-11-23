<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { formatMoney } from '../lib/money'

// 值是後端字串；只在繪圖座標換算時轉成 Number，顯示的金額一律走 formatMoney。
// boundary：歷史快照分界日；落在走勢範圍內時，以垂直線標出，分界日（含）以前的線段畫成虛線。
const props = defineProps<{ points: { date: string; value: string }[]; boundary?: string; label?: string }>()

const H = 170
const PAD_T = 10
const PAD_B = 24
const PAD_R = 10

const wrap = ref<HTMLElement | null>(null)
const W = ref(320)
let ro: ResizeObserver | null = null
onMounted(() => {
  const el = wrap.value
  if (!el) return
  if (el.clientWidth > 0) W.value = el.clientWidth
  if (typeof ResizeObserver !== 'undefined') {
    ro = new ResizeObserver(() => {
      if (el.clientWidth > 0) W.value = el.clientWidth
    })
    ro.observe(el)
  }
})
// 點圖表以外的地方就收起提示
function onDocDown(e: Event) {
  if (wrap.value && !wrap.value.contains(e.target as Node)) active.value = null
}
onMounted(() => document.addEventListener('pointerdown', onDocDown))
onBeforeUnmount(() => {
  ro?.disconnect()
  document.removeEventListener('pointerdown', onDocDown)
})

const nums = computed(() => props.points.map((p) => Number(p.value)))
const minV = computed(() => Math.min(...nums.value))
const maxV = computed(() => Math.max(...nums.value))
const maxText = computed(() => formatMoney(props.points[nums.value.indexOf(maxV.value)]?.value ?? '0'))
const minText = computed(() => formatMoney(props.points[nums.value.indexOf(minV.value)]?.value ?? '0'))
const padL = computed(() => Math.max(maxText.value.length, minText.value.length) * 6.5 + 10)

// 以 UTC 日為單位的時間；日期格式不正確或起訖同日時退回依序號等距。
const days = computed(() => {
  const t = props.points.map((p) => (/^\d{4}-\d{2}-\d{2}$/.test(p.date) ? Date.parse(p.date + 'T00:00:00Z') / 86400000 : NaN))
  const n = t.length
  return n >= 2 && t.every((v) => Number.isFinite(v)) && t[n - 1] > t[0] ? t : null
})
const frac = (i: number) => {
  const t = days.value
  const n = props.points.length
  return t ? (t[i] - t[0]) / (t[n - 1] - t[0]) : i / (n - 1)
}

const xy = computed(() => {
  const span = maxV.value - minV.value
  const plotW = W.value - padL.value - PAD_R
  const plotH = H - PAD_T - PAD_B
  return nums.value.map((v, i) => ({
    x: padL.value + frac(i) * plotW,
    y: span === 0 ? PAD_T + plotH / 2 : PAD_T + (1 - (v - minV.value) / span) * plotH,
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

const dateText = (d: string) => d.replaceAll('-', '/')
const xLabels = computed(() => {
  const pts = props.points
  const n = pts.length
  // 中間標籤：最接近時間中點的內部點
  let mid = Math.floor((n - 1) / 2)
  for (let i = 1; i < n - 1; i++) if (Math.abs(frac(i) - 0.5) < Math.abs(frac(mid) - 0.5)) mid = i
  const labels = [
    { key: 'start', x: xy.value[0].x, anchor: 'start', text: dateText(pts[0].date) },
    { key: 'end', x: xy.value[n - 1].x, anchor: 'end', text: dateText(pts[n - 1].date) },
  ]
  // 少於 3 點時沒有「中間」，不重複標示
  if (n >= 3) labels.splice(1, 0, { key: 'mid', x: xy.value[mid].x, anchor: 'middle', text: dateText(pts[mid].date) })
  return labels
})

const ariaLabel = computed(() => {
  const first = props.points[0]
  const last = props.points[props.points.length - 1]
  return `${props.label ?? '走勢'}：${first.date} ${formatMoney(first.value)}，${last.date} ${formatMoney(last.value)}`
})

// 點擊或拖曳：顯示最近的點
const active = ref<number | null>(null)
function pick(e: PointerEvent) {
  const rect = (e.currentTarget as Element).getBoundingClientRect()
  const x = (e.clientX - rect.left) * (rect.width > 0 ? W.value / rect.width : 1)
  let best = 0
  let bestD = Infinity
  xy.value.forEach((p, i) => {
    const d = Math.abs(p.x - x)
    if (d < bestD) {
      bestD = d
      best = i
    }
  })
  active.value = best
}
function onDown(e: PointerEvent) {
  const el = e.currentTarget as Element
  el.setPointerCapture?.(e.pointerId)
  pick(e)
}
function onLeave(e: PointerEvent) {
  if (e.pointerType === 'mouse') active.value = null
}
function onMove(e: PointerEvent) {
  if (e.buttons > 0 || e.pointerType === 'touch') pick(e)
}
const tip = computed(() => {
  const i = active.value
  if (props.points.length < 2 || i === null || i >= props.points.length) return null
  const p = props.points[i]
  const c = xy.value[i]
  return { x: c.x, y: c.y, date: dateText(p.date), amount: formatMoney(p.value), flip: c.x > W.value / 2 }
})
</script>

<template>
  <div ref="wrap" class="chart">
    <svg
      v-if="points.length >= 2"
      class="svg"
      :width="W"
      :height="H"
      :viewBox="`0 0 ${W} ${H}`"
      role="img"
      :aria-label="ariaLabel"
      @pointerdown="onDown"
      @pointermove="onMove"
      @pointerleave="onLeave"
    >
      <text data-testid="y-max" :x="padL - 6" :y="PAD_T + 4" text-anchor="end" class="tick">{{ maxText }}</text>
      <text data-testid="y-min" :x="padL - 6" :y="H - PAD_B" text-anchor="end" class="tick">{{ minText }}</text>
      <text
        v-for="l in xLabels"
        :key="l.key"
        :data-testid="`x-${l.key}`"
        :x="l.x"
        :y="H - 6"
        :text-anchor="l.anchor"
        class="tick"
      >{{ l.text }}</text>
      <line
        v-if="boundaryIdx >= 0"
        :x1="boundaryX"
        :x2="boundaryX"
        :y1="PAD_T"
        :y2="H - PAD_B"
        stroke="var(--text-muted)"
        stroke-width="1"
        stroke-dasharray="2 3"
        data-testid="boundary-line"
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
        data-testid="line-snapshot"
      />
      <polyline
        :points="computedLine"
        fill="none"
        stroke="var(--accent)"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
        data-testid="line-computed"
      />
      <template v-if="tip">
        <line :x1="tip.x" :x2="tip.x" :y1="PAD_T" :y2="H - PAD_B" stroke="var(--border-strong)" stroke-width="1" />
        <circle :cx="tip.x" :cy="tip.y" r="4" fill="var(--accent)" stroke="var(--bg)" stroke-width="2" />
      </template>
    </svg>
    <p v-else class="empty" data-testid="chart-empty">沒有資料</p>
    <div
      v-if="tip"
      class="tip"
      data-testid="chart-tip"
      :style="{ left: tip.x + 'px', transform: tip.flip ? 'translateX(calc(-100% - 8px))' : 'translateX(8px)' }"
    >
      <span class="tdate">{{ tip.date }}</span>
      <span class="tamt">{{ tip.amount }}</span>
    </div>
  </div>
</template>

<style scoped>
.chart { position: relative; width: 100%; }
.svg { display: block; touch-action: pan-y; user-select: none; }
.tick { font-size: 11px; fill: var(--text-muted); font-variant-numeric: tabular-nums; }
.empty { margin: 0; padding: 24px 0; text-align: center; font-size: 13px; color: var(--text-muted); }
.tip {
  position: absolute;
  top: 0;
  display: flex;
  flex-direction: column;
  padding: 4px 8px;
  font-size: 12px;
  background: var(--bg);
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-control);
  pointer-events: none;
  font-variant-numeric: tabular-nums;
}
.tdate { color: var(--text-muted); }
.tamt { font-weight: 600; }
</style>
