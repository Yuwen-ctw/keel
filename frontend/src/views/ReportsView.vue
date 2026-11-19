<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import { todayTaipei, yearRange, last12Months } from '../lib/dates'
import { formatMoney, formatPercent } from '../lib/money'
import Card from '../components/Card.vue'
import PeriodPicker, { type Range } from '../components/PeriodPicker.vue'

interface Pivot {
  cells: { row: string[]; col: string[]; value: string }[]
  row_totals: Record<string, string>
  col_totals: Record<string, string>
  total: string
  excluded: { draft_count: number; draft_amount: string }
}
interface Definition { id: string; kind: 'ratio' | 'report'; name: string; status: string }
interface Evaluation {
  definition: Definition
  ratio: { period: string; numerator: string; denominator: string; value: string | null }[]
  items: { period: string; item: string; amount: string }[]
  unmapped: { name: string }[]
  excluded: { draft_count: number }
}
interface NwChange {
  start: string; end: string; change: string; investment_change: string; other: string
  incomplete: boolean; excluded: { draft_count: number }
}

type Segment = 'pivot' | 'metrics' | 'networth'
const segment = ref<Segment>('pivot')
const segments: { key: Segment; label: string }[] = [
  { key: 'pivot', label: '支出樞紐' },
  { key: 'metrics', label: '指標' },
  { key: 'networth', label: '淨值變化' },
]
const today = todayTaipei()
const money = (s: string) => formatMoney(s)
const SEP = '\x1f'
const KEYSEP = '\u0000'

// ---------- 支出樞紐 ----------
const range = ref<Range>(yearRange(today, 0))
const cols = ref<'month' | 'year'>('month')
const pivot = ref<Pivot | null>(null)
const pivotCols = ref<'month' | 'year'>('month') // 目前顯示資料對應的欄維度
const pivotError = ref(false)
const pivotLoading = ref(false)
type Sub = { state: 'loading' } | { state: 'error' } | { state: 'ok'; data: Pivot }
const expanded = reactive<Record<string, Sub>>({})
let pivotSeq = 0

const catalog = useCatalog()
const catIdByName = computed(() => {
  const m = new Map<string, string>()
  for (const c of catalog.expense.data.value ?? []) {
    if (c.parent_id === null && c.merged_into === null) m.set(c.name, c.id)
  }
  return m
})

function query(extra: object) {
  return api<Pivot>('POST', '/v1/reports/pivot', {
    from: range.value.from, to: range.value.to, measure: 'sum', ...extra,
  })
}
async function loadPivot() {
  const mine = ++pivotSeq
  pivotLoading.value = true
  pivotError.value = false
  for (const k of Object.keys(expanded)) delete expanded[k]
  const wanted = cols.value
  try {
    const r = await query({ rows: ['category'], cols: [wanted] })
    if (mine === pivotSeq) {
      pivot.value = r
      pivotCols.value = wanted
    }
  } catch {
    if (mine === pivotSeq) {
      pivotError.value = true
      pivot.value = null
    }
  } finally {
    if (mine === pivotSeq) pivotLoading.value = false
  }
}
watch([range, cols], loadPivot, { immediate: true })

const colKeys = computed(() => {
  const set = new Set<string>()
  for (const c of pivot.value?.cells ?? []) set.add(c.col.join(SEP))
  return [...set].sort()
})
function rowsOf(p: Pivot): string[] {
  const set = new Set<string>()
  for (const c of p.cells) set.add(c.row.join(SEP))
  return [...set]
}
const rowKeys = computed(() => (pivot.value ? rowsOf(pivot.value) : []))
function cellMap(p: Pivot): Map<string, string> {
  const m = new Map<string, string>()
  for (const c of p.cells) m.set(c.row.join(SEP) + KEYSEP + c.col.join(SEP), c.value)
  return m
}
const mainCells = computed(() => (pivot.value ? cellMap(pivot.value) : new Map<string, string>()))
const colLabel = (k: string) => (pivotCols.value === 'month' ? k.slice(2).replace('-', '/') : k)
const cellText = (m: Map<string, string>, r: string, c: string) => {
  const v = m.get(r + KEYSEP + c)
  return v === undefined ? '' : money(v)
}

async function toggle(name: string) {
  if (expanded[name]) {
    delete expanded[name]
    return
  }
  const id = catIdByName.value.get(name)
  if (!id) return
  expanded[name] = { state: 'loading' }
  const mine = pivotSeq
  try {
    const data = await query({ rows: ['subcategory'], cols: [pivotCols.value], category_ids: [id] })
    if (mine === pivotSeq && expanded[name]) expanded[name] = { state: 'ok', data }
  } catch {
    if (mine === pivotSeq && expanded[name]) expanded[name] = { state: 'error' }
  }
}
function retrySub(name: string) {
  delete expanded[name]
  void toggle(name)
}

// ---------- 指標 ----------
const defsData = ref<Definition[] | null>(null)
const defsError = ref(false)
async function loadDefs() {
  defsError.value = false
  try {
    defsData.value = (await api<{ items: Definition[] }>('GET', '/v1/metrics')).items.filter((d) => d.status === 'active')
  } catch {
    defsError.value = true
  }
}
const metricId = ref('')
const evaluation = ref<Evaluation | null>(null)
const evalError = ref(false)
const evalLoading = ref(false)
let evalSeq = 0
watch(
  defsData,
  (d) => {
    if (d && d.length && !d.some((x) => x.id === metricId.value)) metricId.value = d[0].id
  },
  { immediate: true },
)
async function loadEval() {
  if (!metricId.value) return
  const mine = ++evalSeq
  evalLoading.value = true
  evalError.value = false
  evaluation.value = null
  try {
    const r = await api<Evaluation>('POST', `/v1/metrics/${metricId.value}/evaluate`, {
      ...last12Months(today),
      period: 'month',
    })
    if (mine === evalSeq) evaluation.value = r
  } catch {
    if (mine === evalSeq) evalError.value = true
  } finally {
    if (mine === evalSeq) evalLoading.value = false
  }
}
// 第一次顯示指標區塊時才載入定義與評估
let defsRequested = false
let evalKey = ''
watch(
  [metricId, segment],
  () => {
    if (segment.value !== 'metrics') return
    if (!defsRequested) {
      defsRequested = true
      void loadDefs()
    }
    if (metricId.value && evalKey !== metricId.value) {
      evalKey = metricId.value
      void loadEval()
    }
  },
  { immediate: true },
)

// 長條圖：Number 只用於座標；顯示的數字都走 formatPercent
const BAR_W = 320
const BAR_H = 140
const PAD_T = 10
const PAD_B = 22
const bars = computed(() => {
  const pts = evaluation.value?.ratio ?? []
  const nums = pts.map((p) => (p.value === null ? 0 : Number(p.value)))
  const max = Math.max(0, ...nums)
  const min = Math.min(0, ...nums)
  const span = max - min || 1
  const plotH = BAR_H - PAD_T - PAD_B
  const zeroY = PAD_T + (max / span) * plotH
  const slot = BAR_W / Math.max(pts.length, 1)
  const w = Math.min(slot * 0.6, 24)
  return {
    zeroY,
    items: pts.map((p, i) => {
      const n = nums[i]
      const h = (Math.abs(n) / span) * plotH
      return {
        key: p.period,
        label: p.period.slice(5),
        text: p.value === null ? '無資料' : formatPercent(p.value),
        has: p.value !== null && h > 0,
        x: i * slot + (slot - w) / 2,
        y: n >= 0 ? zeroY - h : zeroY,
        w,
        h,
        neg: n < 0,
        cx: i * slot + slot / 2,
      }
    }),
  }
})
const chartLabel = computed(
  () => `${evaluation.value?.definition.name ?? '指標'}：近 12 個月，` + bars.value.items.map((b) => `${b.label}月 ${b.text}`).join('，'),
)

// ---------- 淨值變化 ----------
const nwRange = ref<Range>(yearRange(today, 0))
const nw = ref<NwChange | null>(null)
const nwError = ref(false)
const nwLoading = ref(false)
let nwSeq = 0
let nwKey = ''
async function loadNw() {
  const mine = ++nwSeq
  nwError.value = false
  nwLoading.value = true
  nwKey = nwRange.value.from + nwRange.value.to
  try {
    const r = await api<NwChange>('GET', `/v1/reports/net-worth-change?from=${nwRange.value.from}&to=${nwRange.value.to}`)
    if (mine === nwSeq) nw.value = r
  } catch {
    if (mine === nwSeq) nwError.value = true
  } finally {
    if (mine === nwSeq) nwLoading.value = false
  }
}
// 第一次顯示該區塊時才載入；期間變動後再顯示時重載
watch(
  [nwRange, segment],
  () => {
    if (segment.value === 'networth' && nwKey !== nwRange.value.from + nwRange.value.to) void loadNw()
  },
  { immediate: true },
)
const signed = (s: string) => formatMoney(s, { sign: true })
</script>

<template>
  <section class="page">
    <h1 class="title">報表</h1>
    <div class="seg" role="group" aria-label="報表種類">
      <button
        v-for="s in segments"
        :key="s.key"
        type="button"
        class="segbtn tap"
        :aria-pressed="segment === s.key"
        @click="segment = s.key"
      >{{ s.label }}</button>
    </div>

    <Card v-if="segment === 'pivot'">
      <PeriodPicker v-model="range" />
      <div class="chips" role="group" aria-label="欄維度">
        <button type="button" class="chip tap" :aria-pressed="cols === 'month'" @click="cols = 'month'">按月</button>
        <button type="button" class="chip tap" :aria-pressed="cols === 'year'" @click="cols = 'year'">按年</button>
      </div>
      <p v-if="pivotError" class="err" role="alert">
        載入失敗 <button class="link tap" type="button" @click="loadPivot()">重試</button>
      </p>
      <p v-else-if="pivotLoading && !pivot" class="muted">載入中…</p>
      <template v-if="pivot">
        <p v-if="pivot.excluded.draft_count > 0" class="muted">已排除 {{ pivot.excluded.draft_count }} 筆草稿</p>
        <p v-if="pivotLoading" class="muted" role="status">更新中…</p>
        <p v-if="rowKeys.length === 0" class="muted">這段期間沒有支出</p>
        <div v-else class="scroll" :class="{ dim: pivotLoading }">
          <table class="tbl">
            <thead>
              <tr>
                <th scope="col" class="first">分類</th>
                <th v-for="c in colKeys" :key="c" scope="col">{{ colLabel(c) }}</th>
                <th scope="col">合計</th>
              </tr>
            </thead>
            <tbody>
              <template v-for="r in rowKeys" :key="r">
                <tr>
                  <th scope="row" class="first">
                    <button
                      v-if="catIdByName.has(r)"
                      type="button"
                      class="rowbtn tap"
                      :aria-expanded="!!expanded[r]"
                      @click="toggle(r)"
                    >{{ expanded[r] ? '▾' : '▸' }} {{ r }}</button>
                    <span v-else class="rowname">{{ r }}</span>
                  </th>
                  <td v-for="c in colKeys" :key="c">{{ cellText(mainCells, r, c) }}</td>
                  <td class="tot">{{ money(pivot.row_totals[r] ?? '0') }}</td>
                </tr>
                <template v-if="expanded[r]">
                  <tr v-if="expanded[r].state === 'loading'" class="sub">
                    <td :colspan="colKeys.length + 2" class="muted">載入中…</td>
                  </tr>
                  <tr v-else-if="expanded[r].state === 'error'" class="sub">
                    <td :colspan="colKeys.length + 2" class="err">
                      子類載入失敗 <button class="link tap" type="button" @click="retrySub(r)">重試</button>
                    </td>
                  </tr>
                  <template v-else-if="expanded[r].state === 'ok'">
                    <tr v-for="s in rowsOf(expanded[r].data)" :key="r + s" class="sub">
                      <th scope="row" class="first"><span class="rowname indent">{{ s }}</span></th>
                      <td v-for="c in colKeys" :key="c">{{ cellText(cellMap(expanded[r].data), s, c) }}</td>
                      <td class="tot">{{ money(expanded[r].data.row_totals[s] ?? '0') }}</td>
                    </tr>
                  </template>
                </template>
              </template>
            </tbody>
            <tfoot>
              <tr>
                <th scope="row" class="first">合計</th>
                <td v-for="c in colKeys" :key="c">{{ money(pivot.col_totals[c] ?? '0') }}</td>
                <td class="tot">{{ money(pivot.total) }}</td>
              </tr>
            </tfoot>
          </table>
        </div>
      </template>
    </Card>

    <Card v-else-if="segment === 'metrics'">
      <p v-if="defsError" class="err" role="alert">
        載入失敗 <button class="link tap" type="button" @click="loadDefs()">重試</button>
      </p>
      <p v-else-if="!defsData" class="muted">載入中…</p>
      <p v-else-if="defsData.length === 0" class="muted">尚未設定指標</p>
      <template v-else>
        <label class="field">
          <span class="muted">指標（近 12 個月）</span>
          <select v-model="metricId">
            <option v-for="d in defsData" :key="d.id" :value="d.id">{{ d.name }}</option>
          </select>
        </label>
        <p v-if="evalError" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="loadEval()">重試</button>
        </p>
        <p v-else-if="evalLoading || !evaluation" class="muted">載入中…</p>
        <template v-else>
          <p v-if="evaluation.excluded.draft_count > 0" class="muted">已排除 {{ evaluation.excluded.draft_count }} 筆草稿</p>
          <template v-if="evaluation.definition.kind === 'ratio'">
            <svg class="chart" :viewBox="`0 0 ${BAR_W} ${BAR_H}`" role="img" :aria-label="chartLabel">
              <line :x1="0" :x2="BAR_W" :y1="bars.zeroY" :y2="bars.zeroY" class="axis" />
              <template v-for="b in bars.items" :key="b.key">
                <rect v-if="b.has" :x="b.x" :y="b.y" :width="b.w" :height="b.h" rx="3" :class="b.neg ? 'neg' : 'pos'">
                  <title>{{ b.label }}月 {{ b.text }}</title>
                </rect>
                <text :x="b.cx" :y="BAR_H - 6" text-anchor="middle" class="tick">{{ b.label }}</text>
              </template>
            </svg>
            <div class="scroll">
              <table class="tbl">
                <thead>
                  <tr>
                    <th scope="col" class="first">月份</th><th scope="col">分子</th><th scope="col">分母</th><th scope="col">比率</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="p in evaluation.ratio" :key="p.period">
                    <th scope="row" class="first">{{ p.period }}</th>
                    <td>{{ money(p.numerator) }}</td>
                    <td>{{ money(p.denominator) }}</td>
                    <td class="tot">{{ p.value === null ? '—' : formatPercent(p.value) }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </template>
          <p v-else-if="evaluation.items.length === 0" class="muted">此期間沒有資料</p>
          <div v-else class="scroll">
            <table class="tbl">
              <thead>
                <tr><th scope="col" class="first">月份</th><th scope="col" class="left">項目</th><th scope="col">金額</th></tr>
              </thead>
              <tbody>
                <tr v-for="(it, i) in evaluation.items" :key="i">
                  <th scope="row" class="first">{{ it.period }}</th>
                  <td class="left">{{ it.item }}</td>
                  <td class="tot">{{ money(it.amount) }}</td>
                </tr>
              </tbody>
            </table>
            <p v-if="evaluation.unmapped.length" class="muted">未歸類：{{ evaluation.unmapped.map((u) => u.name).join('、') }}</p>
          </div>
        </template>
      </template>
    </Card>

    <Card v-else>
      <PeriodPicker v-model="nwRange" />
      <p v-if="nwError" class="err" role="alert">
        載入失敗 <button class="link tap" type="button" @click="loadNw()">重試</button>
      </p>
      <p v-else-if="!nw" class="muted">載入中…</p>
      <template v-else>
        <p v-if="nwLoading" class="muted" role="status">更新中…</p>
        <dl class="kv" :class="{ dim: nwLoading }">
          <div><dt>期初淨值</dt><dd>{{ money(nw.start) }}</dd></div>
          <div><dt>期末淨值</dt><dd>{{ money(nw.end) }}</dd></div>
          <div class="strong"><dt>變化</dt><dd>{{ signed(nw.change) }}</dd></div>
          <div><dt>投資市值變動</dt><dd>{{ signed(nw.investment_change) }}</dd></div>
          <div><dt>其餘變化</dt><dd>{{ signed(nw.other) }}</dd></div>
        </dl>
        <p v-if="nw.incomplete" class="warn">資料不完整，數字可能不含缺漏項目</p>
        <p v-if="nw.excluded.draft_count > 0" class="muted">已排除 {{ nw.excluded.draft_count }} 筆草稿</p>
      </template>
    </Card>
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; display: flex; flex-direction: column; gap: 12px; }
.title { font-size: 22px; font-weight: 700; margin: 0; padding: 0 4px; }
.seg { display: flex; background: var(--bg-subtle); border-radius: var(--radius-pill); padding: 2px; }
.segbtn { flex: 1; border: 0; background: transparent; font: inherit; font-size: 14px; color: var(--text-muted); border-radius: var(--radius-pill); }
.segbtn[aria-pressed='true'] { background: var(--bg); color: var(--text); font-weight: 600; box-shadow: 0 0 0 1px var(--border); }
.tap { min-height: var(--tap); min-width: var(--tap); }
.chips { display: flex; gap: 8px; margin: 8px 0; }
.chip { padding: 0 16px; border: 1px solid var(--border-strong); border-radius: var(--radius-pill); background: var(--bg); color: var(--text); font: inherit; font-size: 14px; }
.chip[aria-pressed='true'] { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
.dim { opacity: 0.5; }
select { min-height: var(--tap); }
.field { display: flex; flex-direction: column; gap: 4px; margin-bottom: 8px; }
.scroll { overflow-x: auto; margin: 8px -4px 0; }
.tbl { border-collapse: collapse; width: 100%; font-size: 13px; font-variant-numeric: tabular-nums; white-space: nowrap; }
.tbl th, .tbl td { padding: 4px 8px; text-align: right; font-weight: 400; border-bottom: 1px solid var(--border); }
.tbl thead th { font-size: 12px; color: var(--text-muted); }
.tbl .first { text-align: left; position: sticky; left: 0; background: var(--bg); }
.tbl .left { text-align: left; }
.tbl .tot, .tbl tfoot th, .tbl tfoot td { font-weight: 600; }
.tbl tfoot td, .tbl tfoot th { border-top: 1px solid var(--border-strong); border-bottom: 0; }
.rowbtn { background: none; border: 0; font: inherit; color: var(--text); padding: 0 4px; text-align: left; }
.rowname { padding: 0 4px; }
.indent { padding-left: 20px; color: var(--text-muted); }
.sub td, .sub th { color: var(--text-muted); }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: 13px; font-weight: 600; padding: 0; }
.chart { width: 100%; height: auto; margin-top: 8px; }
.axis { stroke: var(--border-strong); stroke-width: 1; }
.pos { fill: var(--accent); }
.neg { fill: var(--danger); }
.tick { font-size: 9px; fill: var(--text-muted); }
.kv { margin: 12px 0 0; display: flex; flex-direction: column; }
.kv > div { display: flex; justify-content: space-between; padding: 10px 0; border-bottom: 1px solid var(--border); font-variant-numeric: tabular-nums; }
.kv dt { color: var(--text-muted); font-size: 14px; }
.kv dd { margin: 0; font-weight: 600; }
.kv .strong dd { font-size: 20px; }
.warn { margin: 8px 0 0; padding: 6px 10px; font-size: 13px; background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: 13px; margin: 8px 0 0; }
.muted { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); }
</style>
