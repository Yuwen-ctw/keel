<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { todayTaipei, timeTaipei } from '../../lib/dates'
import { formatNutrient, listMeals, MEAL_TAG_LABEL, type MealEntry } from '../../lib/diet'
import { useResource } from '../../lib/useResource'
import Card from '../../components/Card.vue'
import MealForm from '../../components/MealForm.vue'
import Sheet from '../../components/Sheet.vue'

const PERIODS = [
  { key: 'this', label: '本月' },
  { key: 'last', label: '上月' },
  { key: '3m', label: '近三個月' },
  { key: 'year', label: '今年' },
  { key: 'custom', label: '自訂' },
]
const WEEKDAYS = ['日', '一', '二', '三', '四', '五', '六']
const pad = (n: number) => String(n).padStart(2, '0')
const monthStart = (y: number, m: number) => `${y}-${pad(m)}-01`
const monthEnd = (y: number, m: number) => `${y}-${pad(m)}-${pad(new Date(Date.UTC(y, m, 0)).getUTCDate())}`
function shiftMonth(y: number, m: number, n: number): [number, number] {
  const idx = y * 12 + (m - 1) - n
  return [Math.floor(idx / 12), (idx % 12) + 1]
}

const today = todayTaipei()
const filters = reactive({ period: 'this', from: '', to: '', q: '' })
const search = ref('')
let timer: ReturnType<typeof setTimeout> | undefined
watch(search, (v) => {
  clearTimeout(timer)
  timer = setTimeout(() => { filters.q = v.trim() }, 300)
})
onBeforeUnmount(() => clearTimeout(timer))

const MAX_DAYS = 400
const spanDays = (from: string, to: string) => (Date.parse(`${to}T00:00:00Z`) - Date.parse(`${from}T00:00:00Z`)) / 86400000 + 1
const customError = computed(() => {
  if (filters.period !== 'custom' || !filters.from || !filters.to) return ''
  if (filters.from > filters.to) return '開始日不可晚於結束日'
  if (spanDays(filters.from, filters.to) > MAX_DAYS) return `期間不可超過 ${MAX_DAYS} 天`
  return ''
})

function range(): { from: string; to: string } {
  const y = Number(today.slice(0, 4))
  const m = Number(today.slice(5, 7))
  switch (filters.period) {
    case 'this': return { from: monthStart(y, m), to: today }
    case 'last': {
      const [ly, lm] = shiftMonth(y, m, 1)
      return { from: monthStart(ly, lm), to: monthEnd(ly, lm) }
    }
    case '3m': {
      const [sy, sm] = shiftMonth(y, m, 2)
      return { from: monthStart(sy, sm), to: today }
    }
    case 'year': return { from: `${y}-01-01`, to: today }
    default: return { from: filters.from, to: filters.to }
  }
}

const res = useResource(async () => {
  // 自訂期間需兩端皆有效且未超過上限才查詢，避免無範圍查詢
  if (filters.period === 'custom' && (customError.value || !filters.from || !filters.to)) return [] as MealEntry[]
  const r = range()
  return listMeals({ from: r.from, to: r.to, q: filters.q })
})
watch(() => [filters.period, filters.from, filters.to, filters.q], () => { void res.reload() })

interface Day { date: string; label: string; energy: string; protein: string; meals: MealEntry[] }
const weekday = (d: string) => WEEKDAYS[new Date(`${d}T00:00:00Z`).getUTCDay()]
const days = computed<Day[]>(() => {
  const by = new Map<string, MealEntry[]>()
  for (const m of res.data.value ?? []) {
    if (!by.has(m.eaten_on)) by.set(m.eaten_on, [])
    by.get(m.eaten_on)!.push(m)
  }
  return [...by.entries()]
    .sort(([a], [b]) => b.localeCompare(a))
    .map(([date, list]) => {
      const meals = [...list].sort((a, b) => a.eaten_at.localeCompare(b.eaten_at))
      const sum = (k: 'energy' | 'protein') => String(Math.round(meals.reduce((s, m) => s + Number(m.nutrients[k]), 0) * 1000) / 1000)
      return {
        date,
        label: `${date.slice(5, 7)}/${date.slice(8, 10)}（${weekday(date)}）`,
        energy: sum('energy'),
        protein: sum('protein'),
        meals,
      }
    })
})

const selected = ref<MealEntry | null>(null)
const open = computed({ get: () => selected.value !== null, set: (v) => { if (!v) selected.value = null } })
function saved() {
  selected.value = null
  void res.reload()
}
</script>

<template>
  <section class="page">
    <h1 class="title">飲食紀錄</h1>
    <div class="chips" role="group" aria-label="期間">
      <button
        v-for="p in PERIODS"
        :key="p.key"
        type="button"
        class="chip tap"
        :aria-pressed="filters.period === p.key"
        @click="filters.period = p.key"
      >{{ p.label }}</button>
    </div>
    <div v-if="filters.period === 'custom'" class="custom">
      <input v-model="filters.from" type="date" aria-label="起日" />
      <span>至</span>
      <input v-model="filters.to" type="date" aria-label="迄日" />
    </div>
    <p v-if="customError" class="err" role="alert">{{ customError }}</p>
    <input v-model="search" type="search" class="search" placeholder="搜尋品名、備註" aria-label="搜尋" />

    <p v-if="res.error.value" class="err" role="alert">
      載入失敗 <button class="link tap" type="button" @click="res.reload()">重試</button>
    </p>
    <p v-else-if="res.loading.value && !res.data.value" class="muted" role="status">載入中…</p>
    <template v-else-if="res.data.value">
      <p v-if="!days.length" class="muted">無紀錄</p>
      <Card v-for="d in days" :key="d.date">
        <div class="dhead" data-testid="day-head">
          <span>{{ d.label }}</span>
          <span>熱量 {{ formatNutrient(d.energy) }} · 蛋白質 {{ formatNutrient(d.protein) }} g</span>
        </div>
        <button
          v-for="m in d.meals"
          :key="m.id"
          type="button"
          class="meal tap"
          data-testid="meal-row"
          @click="selected = m"
        >
          <span class="mt">{{ timeTaipei(m.eaten_at) }}</span>
          <span class="mn">{{ m.meal_tag ? (MEAL_TAG_LABEL[m.meal_tag] ?? m.meal_tag) + ' ' : '' }}{{ m.name }}</span>
          <span class="me">{{ formatNutrient(m.nutrients.energy) }} kcal</span>
        </button>
      </Card>
    </template>

    <Sheet v-model="open" title="修改飲食紀錄">
      <MealForm v-if="selected" mode="posted" :entry="selected" @saved="saved" @cancel="open = false" />
    </Sheet>
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; display: flex; flex-direction: column; gap: 12px; }
.title { font-size: var(--fs-2xl); font-weight: 700; margin: 0; }
.chips { display: flex; gap: 6px; overflow-x: auto; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.chip { flex: none; padding: 0 12px; border: 1px solid var(--border-strong); border-radius: var(--radius-pill); background: var(--bg); color: var(--text); font: inherit; font-size: var(--fs-md); cursor: pointer; }
.chip[aria-pressed='true'] { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
.custom { display: flex; align-items: center; gap: 8px; font-size: var(--fs-md); color: var(--text-muted); flex-wrap: wrap; }
.custom input { min-height: var(--tap); }
.search { min-height: 36px; min-width: 0; }
.dhead { display: flex; justify-content: space-between; gap: 8px; font-size: var(--fs-md); color: var(--text-muted); padding-bottom: 6px; font-variant-numeric: tabular-nums; }
.meal { display: flex; align-items: center; gap: 8px; width: 100%; padding: 6px 0; border: 0; background: none; color: inherit; font: inherit; font-size: var(--fs-body-sm); text-align: left; cursor: pointer; }
.mt { color: var(--text-muted); font-variant-numeric: tabular-nums; font-size: var(--fs-sm); }
.mn { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.me { font-variant-numeric: tabular-nums; white-space: nowrap; }
.link { display: inline-flex; align-items: center; background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.err { color: var(--danger); font-size: var(--fs-md); margin: 0; }
.muted { margin: 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
