<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useCatalog } from '../../lib/catalog'
import { formatDate } from '../../lib/dates'
import { formatMoney } from '../../lib/money'
import { averageDays, calendarCells, clampToToday, heatLevel, monthRange } from '../../lib/reportPeriods'
import { FX_MISSING, peekPivot, pivotKey, queryPivot, slashDate, type PanelTarget, type Pivot, type PivotBody } from './types'
import { useReportVisit } from './visit'

const props = defineProps<{ month: string; category: string; today: string }>()
const emit = defineEmits<{ 'update:category': [id: string]; open: [target: PanelTarget] }>()

const WEEK = ['日', '一', '二', '三', '四', '五', '六']
const visit = useReportVisit()
let shownKey = '' // 畫面上日曆的查詢鍵：背景更新回來時比對這個而非序號

const catalog = useCatalog()
const usable = computed(() =>
  (catalog.expense.data.value ?? []).filter((c) => c.status === 'active' && c.merged_into === null),
)
// 選單：大類，其下有小類時以 optgroup 列出（第一項為大類本身）
const groups = computed(() =>
  usable.value
    .filter((c) => c.parent_id === null)
    .map((p) => ({ parent: p, children: usable.value.filter((c) => c.parent_id === p.id) })),
)
// 目前選的分類不在選單中（例如已封存但仍有歷史支出，從表格「檢視 ›」過來）時另外列出
const extra = computed(() =>
  props.category && !usable.value.some((c) => c.id === props.category)
    ? (catalog.expense.data.value ?? []).find((c) => c.id === props.category) ?? null
    : null,
)
const categoryName = computed(
  () => (catalog.expense.data.value ?? []).find((c) => c.id === props.category)?.name ?? '全部',
)

const pivot = ref<Pivot | null>(null)
const error = ref(false)
const loading = ref(false)
let seq = 0

// 有快取就立即顯示，本次造訪第一次遇到時背景更新一次（失敗保留資料）；沒有快取才顯示載入中與淡化
async function load(force = false) {
  const mine = ++seq
  const body: PivotBody = {
    ...clampToToday(monthRange(props.month), props.today),
    rows: [],
    cols: ['day'],
    category_ids: props.category ? [props.category] : [],
  }
  const key = pivotKey(body)
  const first = visit.firstSeen(key)
  const cached = force ? undefined : peekPivot(body)
  if (cached) {
    pivot.value = cached
    shownKey = key
    loading.value = false
    error.value = false
    if (first)
      queryPivot(body)
        .then((r) => {
          if (shownKey === key) pivot.value = r
        })
        .catch(() => undefined)
    return
  }
  loading.value = true
  error.value = false
  try {
    const r = await queryPivot(body, force)
    if (mine === seq) {
      pivot.value = r
      shownKey = key
    }
  } catch {
    if (mine === seq) {
      error.value = true
      pivot.value = null
      shownKey = ''
    }
  } finally {
    if (mine === seq) loading.value = false
  }
}
watch(() => [props.month, props.category], () => load(), { immediate: true })

const byDay = computed(() => new Map((pivot.value?.cells ?? []).map((c) => [c.col[0], c.value])))
const max = computed(() => Math.max(0, ...[...byDay.value.values()].map(Number)))
const peak = computed(() => {
  if (max.value <= 0) return null
  for (const [d, v] of byDay.value) if (Number(v) === max.value) return { day: d, value: v }
  return null
})
const average = computed(() => {
  const total = Number(pivot.value?.total ?? '0')
  const days = averageDays(props.month, props.today)
  return formatMoney(String(Math.round(total / days)))
})
const cells = computed(() =>
  calendarCells(props.month).map((d) => {
    if (!d) return null
    const v = byDay.value.get(d)
    return { day: d, num: Number(d.slice(8)), value: v, level: v === undefined ? 0 : heatLevel(Number(v), max.value), future: d > props.today }
  }),
)

function select(e: Event) {
  emit('update:category', (e.target as HTMLSelectElement).value)
}

function open(day: string, value: string) {
  emit('open', {
    title: `${categoryName.value} · ${slashDate(day)}`,
    amount: value,
    from: day,
    to: day,
    categoryIds: props.category ? [props.category] : [],
    direct: false,
    bars: null,
    view: null,
  })
}
</script>

<template>
  <div class="dh">
    <select class="cat" :value="category" aria-label="分類" @change="select">
      <option value="">全部</option>
      <option v-if="extra" :value="extra.id">{{ extra.name }}</option>
      <template v-for="g in groups" :key="g.parent.id">
        <optgroup v-if="g.children.length" :label="g.parent.name">
          <option :value="g.parent.id">{{ g.parent.name }}</option>
          <option v-for="c in g.children" :key="c.id" :value="c.id">{{ c.name }}</option>
        </optgroup>
        <option v-else :value="g.parent.id">{{ g.parent.name }}</option>
      </template>
    </select>

    <p v-if="error" class="err" role="alert">
      載入失敗 <button class="link tap" type="button" @click="load(true)">重試</button>
    </p>
    <p v-else-if="loading && !pivot" class="muted">載入中…</p>
    <template v-if="pivot">
      <p v-if="pivot.incomplete" class="warn">{{ FX_MISSING }}</p>
      <p v-if="pivot.excluded.draft_count > 0" class="muted">已排除 {{ pivot.excluded.draft_count }} 筆草稿</p>
      <p class="summary" data-testid="summary">
        <span>合計 <b>{{ formatMoney(pivot.total) }}</b></span>
        <span>日均 <b>{{ average }}</b></span>
        <span v-if="peak">最高 {{ formatDate(peak.day) }} <b>{{ formatMoney(peak.value) }}</b></span>
      </p>
      <div class="cal" :class="{ dim: loading }">
        <span v-for="w in WEEK" :key="w" class="wd">{{ w }}</span>
        <template v-for="(c, i) in cells" :key="i">
          <span v-if="!c" class="day empty" />
          <button
            v-else-if="c.value !== undefined && !c.future"
            type="button"
            class="day"
            :class="c.level ? `lv${c.level}` : ''"
            :data-day="c.day"
            @click="open(c.day, c.value)"
          >
            <span class="num">{{ c.num }}</span>
            <span class="val">{{ formatMoney(c.value) }}</span>
          </button>
          <span v-else class="day" :class="{ future: c.future }" :data-day="c.day"><span class="num">{{ c.num }}</span></span>
        </template>
      </div>
    </template>
  </div>
</template>

<style scoped>
.dh { display: flex; flex-direction: column; gap: 8px; min-width: 0; margin-top: 8px; }
.tap { min-height: var(--tap); }
.cat { min-height: var(--tap); font: inherit; font-size: var(--fs-body-sm); max-width: 100%; }
.dim { opacity: 0.5; }
.summary { display: flex; flex-wrap: wrap; gap: 4px 14px; margin: 0; font-size: var(--fs-md); color: var(--text-muted); font-variant-numeric: tabular-nums; }
.summary b { color: var(--text); font-weight: 600; }
.cal { display: grid; grid-template-columns: repeat(7, minmax(0, 1fr)); gap: 3px; }
.wd { font-size: var(--fs-xs); color: var(--text-muted); text-align: center; padding-bottom: 2px; }
.day {
  min-height: 48px; border: 0; border-radius: 6px; background: var(--bg-subtle);
  display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 1px;
  font: inherit; color: var(--text); padding: 2px 0; min-width: 0; overflow: hidden;
}
button.day { cursor: pointer; }
.day.empty { background: transparent; }
.day.future { opacity: 0.4; }
.num { font-size: var(--fs-xs); color: var(--text-muted); }
.val { font-size: var(--fs-2xs); font-variant-numeric: tabular-nums; max-width: 100%; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.lv1 { background: color-mix(in srgb, var(--accent) 20%, var(--bg)); }
.lv2 { background: color-mix(in srgb, var(--accent) 40%, var(--bg)); }
.lv3 { background: color-mix(in srgb, var(--accent) 65%, var(--bg)); color: var(--on-accent); }
.lv4 { background: color-mix(in srgb, var(--accent) 90%, var(--bg)); color: var(--on-accent); }
.lv3 .num, .lv4 .num { color: var(--on-accent); }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; padding: 0; }
.warn { margin: 0; padding: 6px 10px; font-size: var(--fs-md); background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: var(--fs-md); margin: 8px 0 0; }
.muted { margin: 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
