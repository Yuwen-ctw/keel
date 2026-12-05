<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { cachedGet, peekCache } from '../../lib/queryCache'
import { formatDate } from '../../lib/dates'
import { formatMoney, type Currency } from '../../lib/money'
import { averageDays, monthColumns, monthDays, monthRange } from '../../lib/reportPeriods'
import Sheet from '../Sheet.vue'
import BarChart, { type Bar } from './BarChart.vue'
import { FX_MISSING, UNSPECIFIED, peekPivot, pivotKey, queryPivot, slashDate, type PanelTarget, type Pivot, type PivotBody } from './types'
import { useReportVisit } from './visit'

const props = defineProps<{ target: PanelTarget | null; today: string }>()
const emit = defineEmits<{ close: []; view: [v: NonNullable<PanelTarget['view']>] }>()

interface Expense {
  line_id: string
  date: string
  amount: string
  currency: Currency
  item: string
  merchant: string
}
interface ExpensePage {
  items: Expense[]
  next: string
}

const PAGE = 100
const WEEK = ['日', '一', '二', '三', '四', '五', '六']
const bars = ref<Bar[] | null>(null)
const barsError = ref(false)
const barsIncomplete = ref(false) // 長條圖資料有缺匯率而未計入的外幣支出
const selected = ref<string | null>(null) // 選取的長條；null 為整段
const lastPicked = ref<string | null>(null) // 切回選取期間時恢復的長條
const items = ref<Expense[]>([])
const next = ref('')
const listLoading = ref(false)
const listError = ref(false)
const stale = ref(false) // 切換期間時保留的上一份結果（含「沒有支出」），新明細回來才替換
let loaded = false // 這個儲存格已有一份成功載入的明細結果
let seq = 0 // 換儲存格時遞增，丟棄舊儲存格的回應
let listSeq = 0 // 明細重新載入時遞增，丟棄舊期間的回應
let pages = 0 // 畫面上已接上的明細頁數
let listKey = '' // 畫面上明細第一頁的網址
let barsKey = '' // 畫面上長條圖的查詢鍵：背景更新回來時比對這個而非序號
const visit = useReportVisit()

const open = computed({
  get: () => props.target !== null,
  set: (v: boolean) => {
    if (!v) emit('close')
  },
})
const title = computed(() => (props.target ? `${props.target.title}　${formatMoney(props.target.amount)}` : ''))

// 長條圖的期間：日為該月每天（本月到今天），月為該年每月（今年到本月）
function barKeys(t: PanelTarget): Bar[] {
  if (t.bars === 'day') return monthDays(t.from.slice(0, 7), props.today).map((d) => ({ key: d, label: String(Number(d.slice(8))), value: 0 }))
  return monthColumns(Number(t.from.slice(0, 4)), props.today)
    .reverse()
    .map((m) => ({ key: m, label: String(Number(m.slice(5))), value: 0 }))
}

// 期間標籤：日為「11/14（六）」，月為「2025/03」
function periodLabel(key: string): string {
  if (key.length === 10) return `${formatDate(key)}（${WEEK[new Date(`${key}T00:00:00Z`).getUTCDay()]}）`
  return slashDate(key)
}

const wholeShort = computed(() => (props.target?.bars === 'day' ? '整月' : '全年'))
const total = computed(() => (bars.value ?? []).reduce((s, b) => s + b.value, 0))

const focusRow = computed(() => {
  const t = props.target
  if (!t || !bars.value) return { label: '', amount: '—', average: '' }
  if (selected.value) {
    const b = bars.value.find((x) => x.key === selected.value)
    return { label: periodLabel(selected.value), amount: formatMoney(String(b?.value ?? 0)), average: '' }
  }
  const day = t.bars === 'day'
  const month = t.from.slice(0, 7)
  const label = day ? `${slashDate(month)} 整月` : `${t.from.slice(0, 4)} 全年`
  const n = day ? averageDays(month, props.today) : bars.value.length
  const avg = n > 0 ? formatMoney((total.value / n).toFixed(2)) : '0'
  return { label, amount: formatMoney(String(total.value)), average: `${day ? '日均' : '月均'} ${avg}` }
})

const goLabel = computed(() => {
  const v = props.target?.view
  if (!v) return ''
  return v.mode === 'day' ? '日曆 ›' : `${v.year} 各月 ›`
})

// 長條圖：有快取就立即顯示並預設選取，本次造訪第一次遇到時背景更新一次；
// 背景更新只換長條數值與缺匯率提示，不改使用者的選取，也不重載明細
async function loadBars(t: PanelTarget, mine: number, force = false) {
  bars.value = null
  barsKey = ''
  barsError.value = false
  barsIncomplete.value = false
  const body: PivotBody = {
    from: t.from,
    to: t.to,
    rows: t.direct ? ['subcategory'] : [],
    cols: [t.bars!],
    category_ids: t.categoryIds,
  }
  const key = pivotKey(body)
  const first = visit.firstSeen(key)
  const cached = force ? undefined : peekPivot(body)
  if (cached) {
    barsKey = key
    showBars(t, cached, true)
    if (first)
      queryPivot(body)
        .then((r) => {
          if (barsKey === key) showBars(t, r, false)
        })
        .catch(() => undefined)
    return
  }
  try {
    const r = await queryPivot(body, force)
    if (mine !== seq) return
    barsKey = key
    showBars(t, r, true)
  } catch {
    if (mine === seq) barsError.value = true
  }
}

function showBars(t: PanelTarget, r: Pivot, initial: boolean) {
  const byKey = new Map<string, number>()
  for (const c of r.cells) if (!t.direct || c.row[0] === UNSPECIFIED) byKey.set(c.col[0], Number(c.value))
  const list = barKeys(t).map((b) => ({ ...b, value: byKey.get(b.key) ?? 0 }))
  bars.value = list
  barsIncomplete.value = !!r.incomplete
  if (!initial) return
  // 預設選取金額最高的長條（同額取較早者）；全部小於等於 0 時為整段，點過長條才出現選取期間那一段
  const top = list.reduce<Bar | null>((best, b) => (b.value > 0 && (!best || b.value > best.value) ? b : best), null)
  selected.value = top?.key ?? null
  lastPicked.value = top?.key ?? null
  void loadList(true)
}

function expensePath(t: PanelTarget, before: string): string {
  const k = selected.value
  const r = k ? (k.length === 10 ? { from: k, to: k } : monthRange(k)) : { from: t.from, to: t.to }
  const q = new URLSearchParams({ from: r.from, to: r.to, sort: 'amount', limit: String(PAGE) })
  if (t.categoryIds.length) q.set('category_ids', t.categoryIds.join(','))
  if (t.direct) q.set('direct', 'true')
  if (before) q.set('before', before)
  return `/v1/expenses?${q.toString()}`
}

// reset 時作廢進行中的請求（例如切換期間時上一頁還沒回來），之後的回應一律丟棄；
// 舊明細淡化保留到新明細回來，版面不因「載入中」伸縮；
// 載入下一頁時，進行中就不重複請求；上一頁失敗後只由「重試」按鈕再請求，不自動重送。
// 每一頁以網址走查詢快取：有快取就立即顯示；第一頁在本次造訪第一次遇到時背景更新一次，
// 回來時畫面若仍只有第一頁才替換（已接上後續頁面時不換，避免分頁交界重複或缺漏）。
async function loadList(reset: boolean, force = false) {
  const t = props.target
  if (!t) return
  if (reset) {
    listSeq++
    // 舊期間的第一頁背景更新不得再寫入；新的第一頁顯示時才重新記錄
    listKey = ''
    listLoading.value = false
    stale.value = loaded
    next.value = ''
  } else if (listLoading.value || !next.value) return
  const mine = listSeq
  const path = expensePath(t, reset ? '' : next.value)
  const show = (r: ExpensePage) => {
    items.value = reset ? r.items : [...items.value, ...r.items]
    pages = reset ? 1 : pages + 1
    if (reset) listKey = path
    loaded = true
    next.value = r.next
  }
  const first = visit.firstSeen(path)
  const cached = force ? undefined : peekCache<ExpensePage>(path)
  if (cached) {
    show(cached)
    listLoading.value = false
    listError.value = false
    stale.value = false
    void recheck()
    if (reset && first)
      cachedGet<ExpensePage>(path)
        .then((r) => {
          // 比對畫面上的第一頁而非序號：快速切走再切回同一期間時仍能接上新資料
          if (listKey === path && pages === 1 && !listLoading.value) show(r)
        })
        .catch(() => undefined)
    return
  }
  listLoading.value = true
  listError.value = false
  try {
    const r = await cachedGet<ExpensePage>(path, force)
    if (mine !== listSeq) return
    show(r)
  } catch {
    if (mine !== listSeq) return
    listError.value = true
    if (reset) {
      items.value = []
      loaded = false
    }
  } finally {
    if (mine === listSeq) {
      listLoading.value = false
      stale.value = false
      void recheck()
    }
  }
}

watch(
  () => props.target,
  (t) => {
    seq++
    listSeq++
    listLoading.value = false
    listError.value = false
    stale.value = false
    loaded = false
    pages = 0
    listKey = ''
    barsKey = ''
    bars.value = null
    barsError.value = false
    barsIncomplete.value = false
    selected.value = null
    lastPicked.value = null
    items.value = []
    next.value = ''
    if (!t) return
    if (t.bars) void loadBars(t, seq)
    else void loadList(true)
  },
  { immediate: true },
)

function pick(key: string) {
  if (selected.value === key) return
  selected.value = lastPicked.value = key
  void loadList(true)
}

function showWhole() {
  if (selected.value === null) return
  selected.value = null
  void loadList(true)
}

function showPicked() {
  if (selected.value !== null || !lastPicked.value) return
  selected.value = lastPicked.value
  void loadList(true)
}

// 捲到底自動載入下一頁：列表底部的哨兵進入畫面時觸發
const sentinel = ref<HTMLElement | null>(null)
let observer: IntersectionObserver | undefined
watch(sentinel, (el, old) => {
  if (typeof IntersectionObserver === 'undefined') return
  observer ??= new IntersectionObserver((entries) => {
    if (entries.some((e) => e.isIntersecting) && !listError.value) void loadList(false)
  })
  if (old) observer.unobserve(old)
  if (el) observer.observe(el)
})
// 新一頁載入後哨兵若仍在畫面內，重新觀察以再觸發一次
async function recheck() {
  await nextTick()
  if (!observer || !sentinel.value) return
  observer.unobserve(sentinel.value)
  observer.observe(sentinel.value)
}
onBeforeUnmount(() => observer?.disconnect())

function goView() {
  const v = props.target?.view
  if (!v) return
  emit('view', v)
  emit('close')
}
</script>

<template>
  <Sheet v-model="open" :title="title" fixed>
    <div v-if="target" class="cp">
      <template v-if="target.bars">
        <div class="focus">
          <div class="fmain">
            <span class="flabel">{{ focusRow.label }}</span>
            <span class="famount">{{ focusRow.amount }}</span>
          </div>
          <span v-if="focusRow.average" class="favg">{{ focusRow.average }}</span>
        </div>

        <p v-if="barsIncomplete" class="warn">{{ FX_MISSING }}</p>
        <p v-if="barsError" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="loadBars(target, seq, true)">重試</button>
        </p>
        <div v-else-if="!bars" class="skeleton" aria-hidden="true" />
        <template v-else>
          <BarChart :bars="bars" :selected="selected" :caption="target.title" @pick="pick" />
          <div class="switchrow">
            <div class="seg" role="group" aria-label="明細期間">
              <button
                v-if="lastPicked"
                type="button"
                class="segbtn tap"
                :aria-pressed="selected !== null"
                @click="showPicked"
              >{{ periodLabel(lastPicked) }}</button>
              <button type="button" class="segbtn tap" :aria-pressed="selected === null" @click="showWhole">{{ wholeShort }}</button>
            </div>
            <button v-if="target.view" type="button" class="view tap" @click="goView">{{ goLabel }}</button>
          </div>
        </template>
      </template>

      <div v-if="!target.bars || bars" class="list" :class="{ stale }" :aria-busy="stale ? 'true' : 'false'">
        <ul v-if="items.length" class="rows">
          <li v-for="it in items" :key="it.line_id" class="row">
            <span class="date">{{ formatDate(it.date) }}</span>
            <span class="desc">
              <span class="merchant">{{ it.merchant }}</span>
              <span v-if="it.item" class="item">{{ it.item }}</span>
            </span>
            <span class="amt">{{ formatMoney(it.amount, { currency: it.currency }) }}</span>
          </li>
        </ul>
        <p v-else-if="(!listLoading || stale) && !listError" class="muted">沒有支出</p>
        <p v-if="listError" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="loadList(items.length === 0, true)">重試</button>
        </p>
        <p v-if="listLoading && !stale" class="muted">載入中…</p>
        <div ref="sentinel" class="sentinel" />
      </div>
    </div>
  </Sheet>
</template>

<style scoped>
.cp { display: flex; flex-direction: column; gap: 12px; min-width: 0; }
.tap { min-height: var(--tap); }
.focus { display: flex; align-items: flex-end; justify-content: space-between; gap: 8px; }
.fmain { display: flex; flex-direction: column; min-width: 0; }
.flabel { font-size: var(--fs-sm); color: var(--text-muted); min-height: 1.4em; }
.famount { font-size: var(--fs-xl); font-weight: 700; font-variant-numeric: tabular-nums; }
.favg { font-size: var(--fs-sm); color: var(--text-muted); font-variant-numeric: tabular-nums; }
.skeleton { width: 100%; aspect-ratio: 320 / 132; border-radius: var(--radius-control); background: var(--bg-subtle); }
.switchrow { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.seg { display: flex; background: var(--bg-subtle); border-radius: var(--radius-tag); padding: 2px; }
.segbtn { border: 0; background: transparent; font: inherit; font-size: var(--fs-md); color: var(--text-muted); border-radius: var(--radius-tag); padding: 0 14px; }
.segbtn[aria-pressed='true'] { background: var(--bg); color: var(--text); font-weight: 600; box-shadow: 0 0 0 1px var(--border); }
.rows { list-style: none; margin: 0; padding: 0; }
.row {
  display: grid; grid-template-columns: 3.2em minmax(0, 1fr) auto; gap: 8px; align-items: baseline;
  padding: 10px 0; border-bottom: 1px solid var(--border); font-size: var(--fs-body-sm);
}
.date { color: var(--text-muted); font-size: var(--fs-sm); font-variant-numeric: tabular-nums; }
.desc { display: flex; flex-direction: column; min-width: 0; }
.merchant, .item { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.item { font-size: var(--fs-sm); color: var(--text-muted); }
.amt { font-variant-numeric: tabular-nums; font-weight: 600; }
.sentinel { height: 1px; }
.list { transition: opacity 0.15s; }
.list.stale { opacity: 0.45; }
@media (prefers-reduced-motion: reduce) { .list { transition: none; } }
.view { border: 0; background: none; font: inherit; font-size: var(--fs-body-sm); font-weight: 600; color: var(--accent); padding: 0 4px; }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; padding: 0; }
.warn { margin: 0; padding: 6px 10px; font-size: var(--fs-md); background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: var(--fs-md); margin: 8px 0 0; }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
