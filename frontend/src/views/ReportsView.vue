<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api, ApiError } from '../lib/api'
import { useCatalog, type Category } from '../lib/catalog'
import { todayTaipei, yearRange, last12Months } from '../lib/dates'
import { formatMoney, formatPercent } from '../lib/money'
import Card from '../components/Card.vue'
import Sheet from '../components/Sheet.vue'
import Button from '../components/Button.vue'
import PeriodPicker, { type Range } from '../components/PeriodPicker.vue'

interface Pivot {
  cells: { row: string[]; col: string[]; value: string }[]
  row_totals: Record<string, string>
  col_totals: Record<string, string>
  total: string
  excluded: { draft_count: number; draft_amount: string }
  incomplete?: boolean; missing?: string[]
}
interface Filter { category_ids?: string[]; tag_ids?: string[]; natures?: string[]; account_ids?: string[] }
interface Term { sign: number; source: string; filter?: Filter }
interface Definition {
  id: string; kind: 'ratio' | 'report'; name: string; status: string; year?: number | null
  numerator?: Term[]; denominator?: Term[]; items?: unknown[]
}
interface Evaluation {
  definition: Definition
  ratio: { period: string; numerator: string; denominator: string; value: string | null }[]
  items: { period: string; item: string; amount: string }[]
  unmapped: { name: string }[]
  excluded: { draft_count: number }
  incomplete?: boolean; missing?: string[]
}
type Segment = 'pivot' | 'metrics'
const segment = ref<Segment>('pivot')
const segments: { key: Segment; label: string }[] = [
  { key: 'pivot', label: '樞紐分析' },
  { key: 'metrics', label: '指標' },
]
const today = todayTaipei()
const money = (s: string) => formatMoney(s)
const FX_MISSING = '部分外幣明細缺匯率，未計入'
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
const metricPeriod = ref<'month' | 'year'>('month')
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
    const period = metricPeriod.value
    const r = await api<Evaluation>('POST', `/v1/metrics/${metricId.value}/evaluate`, {
      ...(period === 'month' ? last12Months(today) : { from: `${Number(today.slice(0, 4)) - 4}-01-01`, to: today }),
      period,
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
  [metricId, metricPeriod, segment],
  () => {
    if (segment.value !== 'metrics') return
    if (!defsRequested) {
      defsRequested = true
      void loadDefs()
    }
    if (metricId.value && evalKey !== metricId.value + metricPeriod.value) {
      evalKey = metricId.value + metricPeriod.value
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
        label: metricPeriod.value === 'month' ? p.period.slice(5) : p.period,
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
  () => {
    const unit = metricPeriod.value === 'month' ? '月' : '年'
    return `${evaluation.value?.definition.name ?? '指標'}：${metricPeriod.value === 'month' ? '近 12 個月' : '近五年'}，` +
      bars.value.items.map((b) => `${b.label}${unit} ${b.text}`).join('，')
  },
)


// ---------- 指標定義說明與修改 ----------
const selectedDef = computed(() => defsData.value?.find((d) => d.id === metricId.value) ?? null)
const numTerms = (d: Definition) => d.numerator ?? []
const denTerms = (d: Definition) => d.denominator ?? []
const allTerms = (d: Definition) => [...numTerms(d), ...denTerms(d)]
const catIds = (t: Term) => t.filter?.category_ids ?? []
const isConsumption = (t: Term) => t.source === 'expense' && (t.filter?.natures ?? []).join() === 'consumption'

function termName(t: Term): string {
  if (t.source === 'income') return '計入的收入'
  if (t.source === 'transfer_in') return '轉入'
  if (isConsumption(t)) return '計入的消費'
  if ((t.filter?.natures ?? []).join() === 'business_cost') return '營業成本'
  return '支出'
}
function expr(ts: Term[]): string {
  const body = ts.map((t, i) => (i === 0 ? (t.sign < 0 ? '−' : '') : t.sign < 0 ? ' − ' : ' + ') + termName(t)).join('')
  return ts.length > 1 ? `（${body}）` : body
}
const defText = computed(() => {
  const d = selectedDef.value
  if (!d || d.kind !== 'ratio' || !numTerms(d).length || !denTerms(d).length) return ''
  return `${d.name} = ${expr(numTerms(d))} ÷ ${expr(denTerms(d))}`
})

const topLevel = (list: Category[] | null) =>
  (list ?? []).filter((c) => c.parent_id === null && c.merged_into === null && c.status === 'active')
const incomeOptions = computed(() => topLevel(catalog.income.data.value))
const expenseOptions = computed(() => topLevel(catalog.expense.data.value))
const nameOf = (id: string) =>
  [...(catalog.income.data.value ?? []), ...(catalog.expense.data.value ?? [])].find((c) => c.id === id)?.name ?? '未知分類'

const unionIds = (ts: Term[]) => [...new Set(ts.flatMap(catIds))]
const incomeTerms = computed(() => (selectedDef.value ? allTerms(selectedDef.value).filter((t) => t.source === 'income') : []))
const consumptionTerms = computed(() => (selectedDef.value ? allTerms(selectedDef.value).filter(isConsumption) : []))
const scopeText = (ts: Term[]) => {
  const ids = unionIds(ts)
  return ids.length ? ids.map(nameOf).join('、') : '全部'
}

// 只有「收入項 ± 支出項」、篩選只用分類與資金性質，且各項分類一致時才可在畫面上修改
const sameIds = (ts: Term[]) => ts.every((t) => [...catIds(t)].sort().join() === [...catIds(ts[0])].sort().join())
const editable = computed(() => {
  const d = selectedDef.value
  if (!d || d.kind !== 'ratio' || !incomeTerms.value.length) return false
  if (!catalog.income.data.value || !catalog.expense.data.value) return false
  const outside = allTerms(d).some(
    (t) => (t.source !== 'income' && t.source !== 'expense') || (t.filter?.tag_ids ?? []).length || (t.filter?.account_ids ?? []).length,
  )
  if (outside || !sameIds(incomeTerms.value) || !sameIds(consumptionTerms.value)) return false
  const okIncome = new Set(incomeOptions.value.map((c) => c.id))
  const okExpense = new Set(expenseOptions.value.map((c) => c.id))
  return unionIds(incomeTerms.value).every((id) => okIncome.has(id)) && unionIds(consumptionTerms.value).every((id) => okExpense.has(id))
})

const editOpen = ref(false)
const editIncome = ref<string[]>([])
const editConsume = ref<string[]>([])
const saving = ref(false)
const saveError = ref('')
function openEdit() {
  editIncome.value = incomeTerms.value.length ? [...catIds(incomeTerms.value[0])] : []
  editConsume.value = consumptionTerms.value.length ? [...catIds(consumptionTerms.value[0])] : []
  saveError.value = ''
  editOpen.value = true
}
function withIds(ts: Term[] | undefined, income: string[], consume: string[]): Term[] {
  return (ts ?? []).map((t) => {
    const f = { category_ids: [] as string[], tag_ids: [], natures: [], account_ids: [], ...t.filter }
    if (t.source === 'income') f.category_ids = [...income]
    else if (isConsumption(t)) f.category_ids = [...consume]
    return { sign: t.sign, source: t.source, filter: f }
  })
}
async function saveEdit() {
  const d = selectedDef.value
  if (!d || saving.value) return
  saving.value = true
  saveError.value = ''
  try {
    const saved = await api<Definition>('PUT', `/v1/metrics/${d.id}`, {
      kind: d.kind,
      name: d.name,
      year: d.year ?? null,
      numerator: withIds(d.numerator, editIncome.value, editConsume.value),
      denominator: withIds(d.denominator, editIncome.value, editConsume.value),
      items: d.items ?? [],
    })
    if (defsData.value) defsData.value = defsData.value.map((x) => (x.id === saved.id ? saved : x))
    editOpen.value = false
    evalKey = metricId.value + metricPeriod.value
    void loadEval()
  } catch (e) {
    saveError.value = e instanceof ApiError ? e.message : '儲存失敗，請稍後再試'
  } finally {
    saving.value = false
  }
}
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
        <p v-if="pivot.incomplete" class="warn">{{ FX_MISSING }}</p>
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
          <span class="muted">指標</span>
          <select v-model="metricId">
            <option v-for="d in defsData" :key="d.id" :value="d.id">{{ d.name }}</option>
          </select>
        </label>
        <div v-if="selectedDef" class="defbox" data-testid="metric-def">
          <p v-if="defText" class="formula" data-testid="metric-formula">{{ defText }}</p>
          <p v-if="incomeTerms.length" class="scope">計入的收入類型：<span data-testid="scope-income">{{ scopeText(incomeTerms) }}</span></p>
          <p v-if="consumptionTerms.length" class="scope">計入的消費類型：<span data-testid="scope-consume">{{ scopeText(consumptionTerms) }}</span></p>
          <button v-if="editable" type="button" class="link tap" data-testid="metric-edit" @click="openEdit">修改</button>
          <p v-else-if="selectedDef.kind === 'ratio'" class="muted">此定義的結構較複雜，目前只能檢視。</p>
        </div>
        <div class="chips" role="group" aria-label="檢視期間">
          <button type="button" class="chip tap" :aria-pressed="metricPeriod === 'month'" @click="metricPeriod = 'month'">月</button>
          <button type="button" class="chip tap" :aria-pressed="metricPeriod === 'year'" @click="metricPeriod = 'year'">年</button>
        </div>
        <p v-if="evalError" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="loadEval()">重試</button>
        </p>
        <p v-else-if="evalLoading || !evaluation" class="muted">載入中…</p>
        <template v-else>
          <p v-if="evaluation.incomplete" class="warn">{{ FX_MISSING }}</p>
          <p v-if="evaluation.excluded.draft_count > 0" class="muted">已排除 {{ evaluation.excluded.draft_count }} 筆草稿</p>
          <template v-if="evaluation.definition.kind === 'ratio'">
            <svg class="chart" :viewBox="`0 0 ${BAR_W} ${BAR_H}`" role="img" :aria-label="chartLabel">
              <line :x1="0" :x2="BAR_W" :y1="bars.zeroY" :y2="bars.zeroY" class="axis" />
              <template v-for="b in bars.items" :key="b.key">
                <rect v-if="b.has" :x="b.x" :y="b.y" :width="b.w" :height="b.h" rx="3" :class="b.neg ? 'neg' : 'pos'">
                  <title>{{ b.label }}{{ metricPeriod === 'month' ? '月' : '年' }} {{ b.text }}</title>
                </rect>
                <text :x="b.cx" :y="BAR_H - 6" text-anchor="middle" class="tick">{{ b.label }}</text>
              </template>
            </svg>
            <div class="scroll">
              <table class="tbl">
                <thead>
                  <tr>
                    <th scope="col" class="first">{{ metricPeriod === 'month' ? '月份' : '年度' }}</th><th scope="col">分子</th><th scope="col">分母</th><th scope="col">比率</th>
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
                <tr><th scope="col" class="first">{{ metricPeriod === 'month' ? '月份' : '年度' }}</th><th scope="col" class="left">項目</th><th scope="col">金額</th></tr>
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

    <Sheet v-model="editOpen" title="修改計入範圍">
      <form class="edit" @submit.prevent="saveEdit">
        <fieldset class="grp">
          <legend>計入的收入類型</legend>
          <p class="muted">都不勾選代表全部收入。</p>
          <label v-for="c in incomeOptions" :key="c.id" class="opt tap">
            <input v-model="editIncome" type="checkbox" :value="c.id" /> {{ c.name }}
          </label>
        </fieldset>
        <fieldset v-if="consumptionTerms.length" class="grp">
          <legend>計入的消費類型</legend>
          <p class="muted">都不勾選代表全部消費。</p>
          <label v-for="c in expenseOptions" :key="c.id" class="opt tap">
            <input v-model="editConsume" type="checkbox" :value="c.id" /> {{ c.name }}
          </label>
        </fieldset>
        <p v-if="saveError" class="err" role="alert">{{ saveError }}</p>
        <Button type="submit" block :disabled="saving">{{ saving ? '儲存中…' : '儲存' }}</Button>
      </form>
    </Sheet>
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
.defbox { margin: 4px 0 8px; display: flex; flex-direction: column; align-items: flex-start; gap: 2px; font-size: 13px; }
.defbox p { margin: 0; }
.formula { font-weight: 600; }
.scope { color: var(--text-muted); }
.edit { padding: 12px 18px 18px; display: flex; flex-direction: column; gap: 12px; }
.grp { border: 0; margin: 0; padding: 0; }
.grp legend { font-weight: 600; font-size: 14px; padding: 0; }
.opt { display: flex; align-items: center; gap: 8px; font-size: 14px; }
.warn { margin: 8px 0 0; padding: 6px 10px; font-size: 13px; background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: 13px; margin: 8px 0 0; }
.muted { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); }
</style>
