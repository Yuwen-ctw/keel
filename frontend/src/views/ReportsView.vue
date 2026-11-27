<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import { todayTaipei, yearRange } from '../lib/dates'
import { formatMoney } from '../lib/money'
import Card from '../components/Card.vue'
import PeriodPicker, { type Range } from '../components/PeriodPicker.vue'

interface Pivot {
  cells: { row: string[]; col: string[]; value: string }[]
  row_totals: Record<string, string>
  col_totals: Record<string, string>
  total: string
  excluded: { draft_count: number; draft_amount: string }
  incomplete?: boolean; missing?: string[]
}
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

</script>

<template>
  <section class="page">
    <h1 class="title">報表</h1>

    <Card>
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

  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; display: flex; flex-direction: column; gap: 12px; }
.title { font-size: 22px; font-weight: 700; margin: 0; padding: 0 4px; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.chips { display: flex; gap: 8px; margin: 8px 0; }
.chip { padding: 0 16px; border: 1px solid var(--border-strong); border-radius: var(--radius-pill); background: var(--bg); color: var(--text); font: inherit; font-size: 14px; }
.chip[aria-pressed='true'] { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
.dim { opacity: 0.5; }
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
.warn { margin: 8px 0 0; padding: 6px 10px; font-size: 13px; background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: 13px; margin: 8px 0 0; }
.muted { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); }
</style>
