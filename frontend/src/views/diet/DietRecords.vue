<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { todayTaipei } from '../../lib/dates'
import { listMeals, type MealEntry } from '../../lib/diet'
import { planRange } from '../../lib/recordRange'
import type { MealGroupKey } from '../../lib/mealGroups'
import { useManualCreate } from '../../lib/manualCreate'
import { showNotice } from '../../lib/notice'
import { useResource } from '../../lib/useResource'
import Card from '../../components/Card.vue'
import DraftCard from '../../components/DraftCard.vue'
import Icon from '../../components/Icon.vue'
import MealDayTable from '../../components/MealDayTable.vue'
import MealForm, { type MealSnapshot } from '../../components/MealForm.vue'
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

// 預排不設上限的期間
const OPEN_ENDED = new Set(['this', '3m', 'year'])

const res = useResource(async () => {
  // 自訂期間需兩端皆有效且未超過上限才查詢，避免無範圍查詢
  if (filters.period === 'custom' && (customError.value || !filters.from || !filters.to)) return { entries: [] as MealEntry[], upcoming: [] as MealEntry[] }
  const plan = planRange(range(), today, OPEN_ENDED.has(filters.period))
  return listMeals({ plan, q: filters.q })
})
watch(() => [filters.period, filters.from, filters.to, filters.q], () => { void res.reload() })

interface Day { date: string; label: string; meals: MealEntry[] }
const weekday = (d: string) => WEEKDAYS[new Date(`${d}T00:00:00Z`).getUTCDay()]
const days = computed<Day[]>(() => {
  const by = new Map<string, MealEntry[]>()
  // 預排列（今天以後的已確認與草稿）與範圍內的紀錄合併後依日分組
  for (const m of [...(res.data.value?.upcoming ?? []), ...(res.data.value?.entries ?? [])]) {
    if (!by.has(m.eaten_on)) by.set(m.eaten_on, [])
    by.get(m.eaten_on)!.push(m)
  }
  return [...by.entries()]
    .sort(([a], [b]) => b.localeCompare(a))
    .map(([date, list]) => ({
      date,
      label: `${date.slice(5, 7)}/${date.slice(8, 10)}（${weekday(date)}）`,
      meals: [...list].sort((a, b) => a.eaten_at.localeCompare(b.eaten_at)),
    }))
})
// 各日展開的餐別；重新查詢不清空，已不存在的餐別自然不顯示
const openByDay = ref<Record<string, MealGroupKey[]>>({})

// 草稿開草稿卡，其餘開修改表單
const selected = ref<MealEntry | null>(null)
const selectedDraft = ref<string | null>(null)
const open = computed({ get: () => selected.value !== null, set: (v) => { if (!v) selected.value = null } })
const draftOpen = computed({ get: () => selectedDraft.value !== null, set: (v) => { if (!v) selectedDraft.value = null } })
function select(m: MealEntry) {
  if (m.event_status === 'draft') selectedDraft.value = m.event_id
  else selected.value = m
}
function saved() {
  selected.value = null
  void res.reload()
}
// 確認或捨棄後關閉草稿卡；仍是草稿的修改只重新載入，草稿卡保持開啟
function draftChanged(e: { status: string }) {
  if (e.status !== 'draft') selectedDraft.value = null
  void res.reload()
}

// 手動新增：表單隨面板關閉而卸載，但請求照常完成，所以成功後的重新載入與提示由 onSaved 處理，不靠表單的 saved 事件。
// 已儲存的較早內容（stale）由表單顯示自己的提示，晚於這裡的「已新增」而取代它。
let unmounted = false
onBeforeUnmount(() => { unmounted = true })
const manual = useManualCreate<MealSnapshot>({
  onSaved(outcome) {
    if (outcome === 'created') showNotice('已新增')
    if (!unmounted) void res.reload()
  },
})
const creating = ref(false)
const createKey = ref(0)
function openCreate() {
  createKey.value++
  creating.value = true
}
</script>

<template>
  <section class="page">
    <div class="head">
      <h1 class="title">飲食紀錄</h1>
      <button type="button" class="add tap" aria-label="新增飲食紀錄" @click="openCreate"><Icon name="plus" /></button>
    </div>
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
          <span>{{ d.meals.length }} 筆</span>
        </div>
        <MealDayTable
          :label="`飲食紀錄 ${d.label}`"
          :entries="d.meals"
          :open="openByDay[d.date] ?? []"
          @update:open="openByDay[d.date] = $event"
          @select="select"
        />
      </Card>
    </template>

    <Sheet v-model="draftOpen" title="草稿">
      <DraftCard v-if="selectedDraft" :event-id="selectedDraft" @changed="draftChanged" />
    </Sheet>

    <Sheet v-model="open" title="修改飲食紀錄">
      <MealForm v-if="selected" mode="posted" :entry="selected" @saved="saved" @cancel="open = false" />
    </Sheet>

    <Sheet v-model="creating" title="新增飲食紀錄">
      <MealForm :key="createKey" mode="new" :manual="manual" @saved="creating = false" @cancel="creating = false" />
    </Sheet>
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; display: flex; flex-direction: column; gap: 12px; }
.head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.title { font-size: var(--fs-2xl); font-weight: 700; margin: 0; }
.add { display: inline-flex; align-items: center; justify-content: center; border: 0; background: none; color: var(--accent); cursor: pointer; }
.chips { display: flex; gap: 6px; overflow-x: auto; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.chip { flex: none; padding: 0 12px; border: 1px solid var(--border-strong); border-radius: var(--radius-tag); background: var(--bg); color: var(--text); font: inherit; font-size: var(--fs-md); cursor: pointer; }
.chip[aria-pressed='true'] { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
.custom { display: flex; align-items: center; gap: 8px; font-size: var(--fs-md); color: var(--text-muted); flex-wrap: wrap; }
.custom input { min-height: var(--tap); }
.search { min-height: 36px; min-width: 0; }
.dhead { display: flex; justify-content: space-between; gap: 8px; font-size: var(--fs-md); color: var(--text-muted); padding-bottom: 6px; font-variant-numeric: tabular-nums; }
.link { display: inline-flex; align-items: center; background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.err { color: var(--danger); font-size: var(--fs-md); margin: 0; }
.muted { margin: 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
