<script setup lang="ts">
import Icon from '../components/Icon.vue'
import { computed, onMounted, ref } from 'vue'
import { refreshCatalog } from '../lib/catalog'
import { todayTaipei } from '../lib/dates'
import { shiftMonth } from '../lib/reportPeriods'
import Card from '../components/Card.vue'
import PivotTable from '../components/reports/PivotTable.vue'
import CellPanel from '../components/reports/CellPanel.vue'
import DayHeatmap from '../components/reports/DayHeatmap.vue'
import { slashDate, type Mode, type PanelTarget } from '../components/reports/types'
import { provideReportVisit } from '../components/reports/visit'

provideReportVisit()

// 進入報表頁時讓分類快取跟上其他裝置的異動（30 秒內最多一次）
onMounted(() => refreshCatalog())

const today = todayTaipei()
const thisYear = Number(today.slice(0, 4))
const thisMonth = today.slice(0, 7)

const mode = ref<Mode>('month')
const year = ref(thisYear)
const month = ref(thisMonth)
const dayCategory = ref('') // 日檢視的分類（'' 為全部）
const panel = ref<PanelTarget | null>(null)

const modes: { key: Mode; label: string }[] = [
  { key: 'day', label: '日' },
  { key: 'month', label: '月' },
  { key: 'year', label: '年' },
]

const periodText = computed(() =>
  mode.value === 'year' ? '全部年度' : mode.value === 'month' ? String(year.value) : slashDate(month.value),
)
const atEnd = computed(() => (mode.value === 'month' ? year.value >= thisYear : month.value >= thisMonth))
function step(n: number) {
  if (mode.value === 'month') year.value += n
  else month.value = shiftMonth(month.value, n)
}
const unit = computed(() => (mode.value === 'month' ? '年' : '個月'))

function openPanel(t: PanelTarget) {
  panel.value = t
}

// 面板的「檢視 ›」：月格切到該月的日檢視（同一分類），年格切到該年的月表格
function applyView(v: NonNullable<PanelTarget['view']>) {
  if (v.mode === 'day') {
    if (v.month) month.value = v.month
    dayCategory.value = v.category ?? ''
  } else if (v.year) {
    year.value = v.year
  }
  mode.value = v.mode
}
</script>

<template>
  <section class="page">
    <h1 class="title">報表</h1>
    <Card class="body">
      <div class="top">
        <div class="period">
          <button v-if="mode !== 'year'" type="button" class="nav tap" :aria-label="`上一${unit}`" @click="step(-1)"><Icon name="back" /></button>
          <span class="ptext" data-testid="period">{{ periodText }}</span>
          <button
            v-if="mode !== 'year'"
            type="button"
            class="nav tap"
            :aria-label="`下一${unit}`"
            :disabled="atEnd"
            @click="step(1)"
          ><Icon name="forward" /></button>
        </div>
        <div class="seg" role="group" aria-label="檢視">
          <button
            v-for="m in modes"
            :key="m.key"
            type="button"
            class="segbtn tap"
            :aria-pressed="mode === m.key"
            @click="mode = m.key"
          >{{ m.label }}</button>
        </div>
      </div>
      <PivotTable v-if="mode !== 'day'" :mode="mode" :year="year" :today="today" @open="openPanel" />
      <DayHeatmap v-else v-model:category="dayCategory" :month="month" :today="today" @open="openPanel" />
    </Card>
    <CellPanel :target="panel" :today="today" @close="panel = null" @view="applyView" />
  </section>
</template>

<style scoped>
.page { width: 100%; padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; display: flex; flex-direction: column; gap: 12px; min-width: 0; }
.title { font-size: var(--fs-2xl); font-weight: 700; margin: 0; padding: 0 4px; }
.body { min-width: 0; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.top { display: flex; align-items: center; justify-content: space-between; gap: 6px; flex-wrap: wrap; }
.period { display: flex; align-items: center; gap: 2px; }
.ptext { font-size: var(--fs-lg); font-weight: 600; font-variant-numeric: tabular-nums; padding: 0 4px; min-width: 4em; text-align: center; }
.nav { min-width: 36px; border: 0; background: none; color: var(--text); border-radius: var(--radius-pill); display: inline-flex; align-items: center; justify-content: center; padding: 0; }
.nav:disabled { color: var(--border-strong); }
.seg { display: flex; background: var(--bg-subtle); border-radius: var(--radius-tag); padding: 2px; }
.segbtn { border: 0; background: transparent; font: inherit; font-size: var(--fs-body-sm); color: var(--text-muted); border-radius: var(--radius-tag); padding: 0 12px; min-width: 40px; }
.segbtn[aria-pressed='true'] { background: var(--bg); color: var(--text); font-weight: 600; box-shadow: 0 0 0 1px var(--border); }
</style>
