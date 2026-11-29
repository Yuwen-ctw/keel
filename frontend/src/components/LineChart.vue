<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { formatMoney } from '../lib/money'
import { fontSize } from '../lib/fontSize'

// 值是後端字串；只在繪圖座標換算時轉成 Number，顯示的金額一律走 formatMoney。
// source：點的來源；兩端都是 Excel 匯入（import）的線段畫成虛線，點選時顯示來源。
type Source = 'import' | 'computed' | 'live'
const props = defineProps<{ points: { date: string; value: string; source?: Source }[]; label?: string }>()
const SOURCE_TEXT: Record<Source, string> = { import: 'Excel 匯入', computed: '月底快照', live: '即時計算' }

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
// 刻度字級（.tick 為 --fs-xs，根字級的 0.7333）依目前根字級計算，切換字體大小時重算；數字每字約 0.6 個字級寬
const tickPx = computed(() => {
  void fontSize.value
  const rootPx = parseFloat(getComputedStyle(document.documentElement).fontSize)
  return (rootPx > 0 ? rootPx : 15) * 0.7333
})
const padL = computed(() => Math.max(maxText.value.length, minText.value.length) * tickPx.value * 0.6 + 10)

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

// 把相鄰線段依「兩端都是 Excel 匯入」與否分組，相鄰的組共用端點。
const segments = computed(() => {
  const pts = props.points
  const out: { dashed: boolean; points: string }[] = []
  let start = 0
  const dashedAt = (i: number) => pts[i].source === 'import' && pts[i + 1].source === 'import'
  for (let i = 1; i < pts.length; i++) {
    if (i === pts.length - 1 || dashedAt(i) !== dashedAt(start)) {
      out.push({ dashed: dashedAt(start), points: fmt(xy.value.slice(start, i + 1)) })
      start = i
    }
  }
  return out
})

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
  // 少於 3 點時沒有「中間」，不重複標示；與起迄標籤的間距不足 4 時也不顯示
  if (n >= 3) {
    const text = dateText(pts[mid].date)
    const half = (text.length * tickPx.value * 0.6) / 2
    const x = xy.value[mid].x
    const startEnd = labels[0].x + labels[0].text.length * tickPx.value * 0.6
    const endStart = labels[1].x - labels[1].text.length * tickPx.value * 0.6
    if (x - half - startEnd >= 4 && endStart - (x + half) >= 4) labels.splice(1, 0, { key: 'mid', x, anchor: 'middle', text })
  }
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
  return { x: c.x, y: c.y, date: dateText(p.date), amount: formatMoney(p.value), source: p.source ? SOURCE_TEXT[p.source] : '', flip: c.x > W.value / 2 }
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
      <polyline
        v-for="(seg, i) in segments"
        :key="i"
        :points="seg.points"
        fill="none"
        stroke="var(--accent)"
        stroke-width="2"
        :stroke-dasharray="seg.dashed ? '4 3' : undefined"
        stroke-linecap="round"
        stroke-linejoin="round"
        :data-testid="seg.dashed ? 'line-import' : 'line-computed'"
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
      <span v-if="tip.source" class="tsrc">{{ tip.source }}</span>
    </div>
  </div>
</template>

<style scoped>
.chart { position: relative; width: 100%; }
.svg { display: block; touch-action: pan-y; user-select: none; }
.tick { font-size: var(--fs-xs); fill: var(--text-muted); font-variant-numeric: tabular-nums; }
.empty { margin: 0; padding: 24px 0; text-align: center; font-size: var(--fs-md); color: var(--text-muted); }
.tip {
  position: absolute;
  top: 0;
  display: flex;
  flex-direction: column;
  padding: 4px 8px;
  font-size: var(--fs-sm);
  background: var(--bg);
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-control);
  pointer-events: none;
  font-variant-numeric: tabular-nums;
}
.tdate { color: var(--text-muted); }
.tamt { font-weight: 600; }
.tsrc { color: var(--text-muted); }
</style>
