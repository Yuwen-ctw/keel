<script setup lang="ts">
import { computed, ref } from 'vue'
import { formatNutrient, NUTRIENTS, type NutrientKey, type SummaryGroup, type Target } from '../lib/diet'
import { formatDate } from '../lib/dates'

const props = defineProps<{ groups: SummaryGroup[]; nutrient: NutrientKey; target?: Target; period: 'day' | 'week' | 'month' }>()

const meta = computed(() => NUTRIENTS.find((n) => n.key === props.nutrient)!)
const max = computed(() => props.target?.max ?? null)
const min = computed(() => props.target?.min ?? null)

const title = computed(() => {
  const label = meta.value.label
  if (min.value !== null && max.value !== null) return `${label} ${formatNutrient(min.value)}–${formatNutrient(max.value)}`
  if (max.value !== null) return `${label} ≤${formatNutrient(max.value)}`
  if (min.value !== null) return `${label} ≥${formatNutrient(min.value)}`
  return label
})

// 每組的超標／未達天數：優先採用後端的 breaches；沒有時以數值與門檻比較（只在 day）
function breach(g: SummaryGroup): { over: number; under: number } {
  const b = g.breaches?.[props.nutrient]
  if (b) return b
  if (props.period !== 'day' || g.recorded_days === 0) return { over: 0, under: 0 }
  const v = Number(g.values[props.nutrient])
  return {
    over: max.value !== null && v > Number(max.value) ? 1 : 0,
    under: min.value !== null && v < Number(min.value) ? 1 : 0,
  }
}

const top = computed(() =>
  Math.max(1, ...props.groups.map((g) => Number(g.values[props.nutrient])), Number(max.value ?? 0), Number(min.value ?? 0)),
)
const bars = computed(() =>
  props.groups.map((g) => {
    const v = Number(g.values[props.nutrient])
    const bad = breach(g).over + breach(g).under
    let cls: string
    if (props.period === 'day') cls = bad > 0 ? 'alert' : 'ok'
    else {
      const r = g.days > 0 ? bad / g.days : 0
      cls = `lvl-${r === 0 ? 0 : r <= 0.25 ? 1 : r <= 0.5 ? 2 : 3}`
    }
    return { g, cls, pct: v > 0 ? Math.max(2, (v / top.value) * 100) : 0 }
  }),
)
const maxPct = computed(() => (max.value === null ? null : (Number(max.value) / top.value) * 100))
const minPct = computed(() => (min.value === null ? null : (Number(min.value) / top.value) * 100))

const summary = computed(() => {
  if (max.value === null && min.value === null) return null
  let over = 0
  let under = 0
  let days = 0
  for (const g of props.groups) {
    const b = breach(g)
    over += b.over
    under += b.under
    days += g.days
  }
  const marks: string[] = []
  const spoken: string[] = []
  if (max.value !== null) { marks.push(`▲${over}`); spoken.push(`超標 ${over} 天`) }
  if (min.value !== null) { marks.push(`▼${under}`); spoken.push(`未達 ${under} 天`) }
  return { text: `${marks.join(' ')} / ${days} 天`, label: `${spoken.join('、')}，共 ${days} 天` }
})

const picked = ref<string | null>(null)
const pickedGroup = computed(() => props.groups.find((g) => g.key === picked.value) ?? null)
const periodText = (g: SummaryGroup) => (g.from === g.to ? formatDate(g.from) : `${formatDate(g.from)}～${formatDate(g.to)}`)
</script>

<template>
  <div class="trend">
    <div class="head">
      <span class="ttl">{{ title }}</span>
      <span v-if="summary" class="sum" role="img" :aria-label="summary.label" data-testid="trend-summary">{{ summary.text }}</span>
    </div>
    <div class="plot">
      <div v-if="maxPct !== null" class="line" :style="{ bottom: maxPct + '%' }" />
      <div v-if="minPct !== null" class="line" :style="{ bottom: minPct + '%' }" />
      <div class="bars">
        <button
          v-for="b in bars"
          :key="b.g.key"
          type="button"
          class="bar"
          :class="[b.cls, { picked: b.g.key === picked }]"
          data-testid="bar"
          :aria-label="`${periodText(b.g)} ${formatNutrient(b.g.values[nutrient])} ${meta.unit}`"
          @click="picked = picked === b.g.key ? null : b.g.key"
        ><span class="fill" :style="{ height: b.pct + '%' }" /></button>
      </div>
    </div>
    <div v-if="pickedGroup" class="picked-text" data-testid="picked">
      {{ periodText(pickedGroup) }}　{{ formatNutrient(pickedGroup.values[nutrient]) }} {{ meta.unit }}
    </div>
  </div>
</template>

<style scoped>
.trend { display: flex; flex-direction: column; gap: 6px; }
.head { display: flex; justify-content: space-between; align-items: baseline; gap: 8px; }
.ttl { font-size: var(--fs-body-sm); font-weight: 600; }
.sum { font-size: var(--fs-sm); color: var(--text-muted); font-variant-numeric: tabular-nums; }
.plot { position: relative; height: 96px; border-bottom: 1px solid var(--border); }
.line { position: absolute; left: 0; right: 0; border-top: 1px dashed var(--border-strong); pointer-events: none; }
.bars { position: absolute; inset: 0; display: flex; align-items: flex-end; gap: 2px; }
.bar { flex: 1 1 0; min-width: 2px; height: 100%; padding: 0; border: 0; background: transparent; display: flex; align-items: flex-end; cursor: pointer; }
.fill { display: block; width: 100%; border-radius: 2px 2px 0 0; background: var(--accent); opacity: 0.85; }
.bar.picked .fill { opacity: 1; outline: 2px solid var(--text); outline-offset: 1px; }
.bar.alert .fill, .bar.lvl-3 .fill { background: var(--danger); opacity: 1; }
.bar.lvl-1 .fill { background: color-mix(in srgb, var(--danger) 35%, var(--accent)); }
.bar.lvl-2 .fill { background: color-mix(in srgb, var(--danger) 65%, var(--accent)); }
.picked-text { font-size: var(--fs-sm); color: var(--text-muted); font-variant-numeric: tabular-nums; }
</style>
