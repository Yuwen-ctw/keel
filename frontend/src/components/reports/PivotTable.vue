<script setup lang="ts">
import Icon from '../Icon.vue'
import { computed, reactive, ref, watch } from 'vue'
import { formatMoney } from '../../lib/money'
import { clampToToday, monthColumns, monthRange, yearRangeOf } from '../../lib/reportPeriods'
import { FX_MISSING, SEP, UNSPECIFIED, peekPivot, pivotKey, queryPivot, slashDate, type PanelTarget, type Pivot, type PivotBody } from './types'
import { useReportVisit } from './visit'

const props = defineProps<{ mode: 'month' | 'year'; year: number; today: string }>()
const emit = defineEmits<{ open: [target: PanelTarget] }>()

const KEYSEP = '\u0000'
const visit = useReportVisit()
// 畫面上主表格與各展開子類對應的查詢鍵：背景更新回來時比對這個而非序號，快速切走再切回仍能接上新資料
let shownKey = ''
const subKeys = new Map<string, string>()
const money = (s: string) => formatMoney(s)

const pivot = ref<Pivot | null>(null)
const shownMode = ref<'month' | 'year'>(props.mode) // 目前資料對應的模式
const shownYear = ref(props.year)
const error = ref(false)
const loading = ref(false)
type Sub = { state: 'loading' } | { state: 'error' } | { state: 'ok'; data: Pivot; cells: Map<string, string> }
const expanded = reactive<Record<string, Sub>>({})
let seq = 0

// 列對應的分類 ID 與是否有子分類取自後端的 row_meta，不依賴前端分類快取
const metaOf = (r: string) => pivot.value?.row_meta?.[r]

// 今年的資料只取到今天，讓合計與看得到的欄位一致
function range(mode: 'month' | 'year', year: number): { from: string; to: string } {
  const thisYear = Number(props.today.slice(0, 4))
  if (mode === 'year') return { from: '1900-01-01', to: props.today }
  const r = yearRangeOf(year)
  return year === thisYear ? { from: r.from, to: props.today } : r
}

// 有快取就立即顯示，本次造訪第一次遇到時背景更新一次（失敗保留資料）；沒有快取才顯示載入中與淡化
async function load(force = false) {
  const mine = ++seq
  const mode = props.mode
  const year = props.year
  const body: PivotBody = { ...range(mode, year), rows: ['category'], cols: [mode] }
  const key = pivotKey(body)
  const show = (r: Pivot) => {
    const changed = shownKey !== key
    pivot.value = r
    shownKey = key
    shownMode.value = mode
    shownYear.value = year
    // 期間或模式改變：已展開的大類以新期間重查，新資料沒有子分類的收合；同期間的背景更新不動展開列
    if (!changed) return
    for (const name of Object.keys(expanded)) {
      delete expanded[name]
      if (r.row_meta?.[name]?.has_children) void toggle(name)
    }
  }
  const first = visit.firstSeen(key)
  const cached = force ? undefined : peekPivot(body)
  if (cached) {
    show(cached)
    loading.value = false
    error.value = false
    if (first)
      queryPivot(body)
        .then((r) => {
          if (shownKey === key) show(r)
        })
        .catch(() => undefined)
    return
  }
  loading.value = true
  error.value = false
  try {
    const r = await queryPivot(body, force)
    if (mine !== seq) return
    show(r)
  } catch {
    if (mine !== seq) return
    error.value = true
    pivot.value = null
    shownKey = ''
  } finally {
    if (mine === seq) loading.value = false
  }
}
watch(() => [props.mode, props.year], () => load(), { immediate: true })

const colKeys = computed(() => {
  if (shownMode.value === 'month') return monthColumns(shownYear.value, props.today)
  const set = new Set<string>()
  for (const c of pivot.value?.cells ?? []) set.add(c.col.join(SEP))
  return [...set].sort().reverse()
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
const colLabel = (k: string) => slashDate(k)

async function toggle(name: string, force = false) {
  if (expanded[name]) {
    delete expanded[name]
    return
  }
  const ids = metaOf(name)?.ids
  if (!ids?.length) return
  const body: PivotBody = {
    ...range(shownMode.value, shownYear.value),
    rows: ['subcategory'],
    cols: [shownMode.value],
    category_ids: ids,
  }
  const key = pivotKey(body)
  subKeys.set(name, key)
  const ok = (data: Pivot) => ({ state: 'ok' as const, data, cells: cellMap(data) })
  const show = (data: Pivot) => {
    if (subKeys.get(name) === key && expanded[name]) expanded[name] = ok(data)
  }
  const first = visit.firstSeen(key)
  const cached = force ? undefined : peekPivot(body)
  if (cached) {
    expanded[name] = ok(cached)
    if (first)
      queryPivot(body)
        .then((r) => {
          if (expanded[name]?.state === 'ok' && subKeys.get(name) === key) expanded[name] = ok(r)
        })
        .catch(() => undefined)
    return
  }
  expanded[name] = { state: 'loading' }
  try {
    show(await queryPivot(body, force))
  } catch {
    if (subKeys.get(name) === key && expanded[name]) expanded[name] = { state: 'error' }
  }
}
function retrySub(name: string) {
  delete expanded[name]
  void toggle(name, true)
}

// 子列的 row_meta（展開完成時才有）
function subMetaOf(parent: string, sub: string) {
  const s = expanded[parent]
  return s?.state === 'ok' ? s.data.row_meta?.[sub] : undefined
}

// 點儲存格：parent 為大類名稱，sub 為小類名稱（大類列為 null）。
// 同名的列可能對應多個分類（合併後），明細以該列全部的分類 ID 查詢。
function open(parent: string, sub: string | null, col: string, value: string) {
  const parentIds = metaOf(parent)?.ids
  if (!parentIds?.length) return
  const direct = sub === UNSPECIFIED
  const ids = sub === null || direct ? parentIds : subMetaOf(parent, sub)?.ids
  if (!ids?.length) return
  const id = ids[0]
  const name = sub === null ? parent : direct ? `${parent} ${UNSPECIFIED}` : sub
  const month = shownMode.value === 'month'
  emit('open', {
    title: `${name} · ${slashDate(col)}`,
    amount: value,
    ...clampToToday(month ? monthRange(col) : yearRangeOf(Number(col)), props.today),
    categoryIds: ids,
    direct,
    bars: month ? 'day' : 'month',
    view: month ? { mode: 'day', month: col, category: id } : { mode: 'month', year: Number(col) },
  })
}
</script>

<template>
  <div class="pt">
    <p v-if="error" class="err" role="alert">
      載入失敗 <button class="link tap" type="button" @click="load(true)">重試</button>
    </p>
    <p v-else-if="loading && !pivot" class="muted">載入中…</p>
    <template v-if="pivot">
      <p v-if="pivot.incomplete" class="warn">{{ FX_MISSING }}</p>
      <p v-if="pivot.excluded.draft_count > 0" class="muted">已排除 {{ pivot.excluded.draft_count }} 筆草稿</p>
      <p v-if="rowKeys.length === 0" class="muted">這段期間沒有支出</p>
      <div v-else class="scroll" :class="{ dim: loading }">
        <table class="tbl">
          <thead>
            <tr>
              <th scope="col" class="c1">分類</th>
              <th v-for="c in colKeys" :key="c" scope="col">{{ colLabel(c) }}</th>
              <th scope="col">合計</th>
            </tr>
          </thead>
          <tbody>
            <template v-for="r in rowKeys" :key="r">
              <tr>
                <th scope="row" class="c1">
                  <button
                    v-if="metaOf(r)?.has_children"
                    type="button"
                    class="rowbtn tap"
                    :aria-expanded="!!expanded[r]"
                    @click="toggle(r)"
                  ><Icon name="forward" size="sm" class="caret" :class="{ on: expanded[r] }" /><span class="rowtext">{{ r }}</span></button>
                  <span v-else class="rowbtn"><span class="caret-space" aria-hidden="true" /><span class="rowtext">{{ r }}</span></span>
                </th>
                <td v-for="c in colKeys" :key="c">
                  <button
                    v-if="mainCells.has(r + KEYSEP + c) && metaOf(r)"
                    type="button"
                    class="cell"
                    :data-cell="`${r}|${c}`"
                    @click="open(r, null, c, mainCells.get(r + KEYSEP + c)!)"
                  >{{ money(mainCells.get(r + KEYSEP + c)!) }}</button>
                  <template v-else-if="mainCells.has(r + KEYSEP + c)">{{ money(mainCells.get(r + KEYSEP + c)!) }}</template>
                </td>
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
                    <th scope="row" class="c1"><span class="rowname indent">{{ s }}</span></th>
                    <td v-for="c in colKeys" :key="c">
                      <button
                        v-if="expanded[r].cells.has(s + KEYSEP + c) && subMetaOf(r, s)"
                        type="button"
                        class="cell"
                        :data-cell="`${r}/${s}|${c}`"
                        @click="open(r, s, c, expanded[r].cells.get(s + KEYSEP + c)!)"
                      >{{ money(expanded[r].cells.get(s + KEYSEP + c)!) }}</button>
                    </td>
                    <td class="tot">{{ money(expanded[r].data.row_totals[s] ?? '0') }}</td>
                  </tr>
                </template>
              </template>
            </template>
          </tbody>
          <tfoot>
            <tr>
              <th scope="row" class="c1">合計</th>
              <td v-for="c in colKeys" :key="c">{{ pivot.col_totals[c] ? money(pivot.col_totals[c]) : '' }}</td>
              <td class="tot">{{ money(pivot.total) }}</td>
            </tr>
          </tfoot>
        </table>
      </div>
    </template>
  </div>
</template>

<style scoped>
.pt { min-width: 0; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.dim { opacity: 0.5; }
.scroll { overflow-x: auto; margin: 8px -4px 0; max-width: 100%; -webkit-overflow-scrolling: touch; }
.tbl { border-collapse: separate; border-spacing: 0; font-size: var(--fs-md); font-variant-numeric: tabular-nums; white-space: nowrap; }
.tbl th, .tbl td { padding: 0 8px; height: 40px; text-align: right; font-weight: 400; border-bottom: 1px solid var(--border); }
.tbl thead th { font-size: var(--fs-sm); color: var(--text-muted); height: 32px; }
.tbl .c1 {
  position: sticky; left: 0; z-index: 1; background: var(--bg); text-align: left;
  width: 6.9333rem; min-width: 6.9333rem; max-width: 6.9333rem; overflow: hidden; text-overflow: ellipsis;
  box-shadow: inset -1px 0 0 var(--border-strong);
}
.tbl .tot, .tbl tfoot th, .tbl tfoot td { font-weight: 600; }
.tbl tfoot td, .tbl tfoot th { border-top: 1px solid var(--border-strong); border-bottom: 0; }
.rowbtn { background: none; border: 0; font: inherit; color: var(--text); padding: 0 4px; text-align: left; max-width: 100%; display: inline-flex; align-items: center; gap: 2px; }
.rowtext { min-width: 0; overflow: hidden; text-overflow: ellipsis; }
.caret { color: var(--text-muted); transition: transform 0.15s; }
.caret.on { transform: rotate(90deg); }
/* 沒有子分類的大類：與箭頭同寬的空白，讓文字與可展開的列對齊 */
.caret-space { flex: none; width: var(--icon-sm); height: var(--icon-sm); }
.rowname { padding: 0 4px; }
.indent { padding-left: 20px; color: var(--text-muted); }
.sub td, .sub th { color: var(--text-muted); }
.cell {
  background: none; border: 0; font: inherit; color: inherit; padding: 0; margin: 0;
  min-height: var(--tap); width: 100%; text-align: right; cursor: pointer;
}
.cell:hover { color: var(--accent); }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; padding: 0; }
.warn { margin: 8px 0 0; padding: 6px 10px; font-size: var(--fs-md); background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: var(--fs-md); margin: 8px 0 0; }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
