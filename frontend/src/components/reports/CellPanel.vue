<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '../../lib/api'
import { formatDate } from '../../lib/dates'
import { formatMoney, type Currency } from '../../lib/money'
import { monthColumns, monthDays, monthRange } from '../../lib/reportPeriods'
import Sheet from '../Sheet.vue'
import BarChart, { type Bar } from './BarChart.vue'
import { FX_MISSING, UNSPECIFIED, queryPivot, type PanelTarget } from './types'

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
const tab = ref<'bars' | 'detail'>('bars')
const bars = ref<Bar[] | null>(null)
const barsError = ref(false)
const narrowed = ref<{ from: string; to: string } | null>(null) // 點長條後縮小的明細期間
const items = ref<Expense[]>([])
const next = ref('')
const listLoading = ref(false)
const listError = ref(false)
const barsIncomplete = ref(false) // 長條圖資料有缺匯率而未計入的外幣支出
let seq = 0 // 換儲存格時遞增，丟棄舊儲存格的回應
let listSeq = 0 // 明細重新載入時遞增，丟棄舊期間的回應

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

async function loadBars(t: PanelTarget, mine: number) {
  bars.value = null
  barsError.value = false
  barsIncomplete.value = false
  try {
    const r = await queryPivot({
      from: t.from,
      to: t.to,
      rows: t.direct ? ['subcategory'] : [],
      cols: [t.bars!],
      category_ids: t.categoryIds,
    })
    if (mine !== seq) return
    const byKey = new Map<string, number>()
    for (const c of r.cells) if (!t.direct || c.row[0] === UNSPECIFIED) byKey.set(c.col[0], Number(c.value))
    bars.value = barKeys(t).map((b) => ({ ...b, value: byKey.get(b.key) ?? 0 }))
    barsIncomplete.value = !!r.incomplete
  } catch {
    if (mine === seq) barsError.value = true
  }
}

function expensePath(t: PanelTarget, before: string): string {
  const r = narrowed.value ?? { from: t.from, to: t.to }
  const q = new URLSearchParams({ from: r.from, to: r.to, sort: 'amount', limit: String(PAGE) })
  if (t.categoryIds.length) q.set('category_ids', t.categoryIds.join(','))
  if (t.direct) q.set('direct', 'true')
  if (before) q.set('before', before)
  return `/v1/expenses?${q.toString()}`
}

// reset 時作廢進行中的請求（例如切換期間時上一頁還沒回來），之後的回應一律丟棄；
// 載入下一頁時，進行中就不重複請求。
async function loadList(reset: boolean) {
  const t = props.target
  if (!t) return
  if (reset) {
    listSeq++
    listLoading.value = false
    items.value = []
    next.value = ''
  } else if (listLoading.value) return
  const mine = listSeq
  listLoading.value = true
  listError.value = false
  try {
    const r = await api<ExpensePage>('GET', expensePath(t, reset ? '' : next.value))
    if (mine !== listSeq) return
    items.value = [...items.value, ...r.items]
    next.value = r.next
  } catch {
    if (mine === listSeq) listError.value = true
  } finally {
    if (mine === listSeq) listLoading.value = false
  }
}

watch(
  () => props.target,
  (t) => {
    seq++
    listSeq++
    listLoading.value = false
    narrowed.value = null
    items.value = []
    next.value = ''
    if (!t) return
    tab.value = t.bars ? 'bars' : 'detail'
    if (t.bars) void loadBars(t, seq)
    else void loadList(true)
  },
  { immediate: true },
)

function showTab(v: 'bars' | 'detail') {
  if (tab.value === v) return
  tab.value = v
  if (v === 'detail') {
    narrowed.value = null
    void loadList(true)
  }
}

function pick(key: string) {
  narrowed.value = key.length === 10 ? { from: key, to: key } : monthRange(key)
  tab.value = 'detail'
  void loadList(true)
}

function onScroll(e: Event) {
  const el = e.target as HTMLElement
  if (next.value && !listLoading.value && el.scrollTop + el.clientHeight >= el.scrollHeight - 40) void loadList(false)
}

function goView() {
  const v = props.target?.view
  if (!v) return
  emit('view', v)
  emit('close')
}
</script>

<template>
  <Sheet v-model="open" :title="title">
    <div v-if="target" class="cp">
      <div v-if="target.bars" class="tabs" role="group" aria-label="顯示方式">
        <button type="button" class="tabbtn tap" :aria-pressed="tab === 'bars'" @click="showTab('bars')">長條圖</button>
        <button type="button" class="tabbtn tap" :aria-pressed="tab === 'detail'" @click="showTab('detail')">明細</button>
      </div>

      <p v-if="barsIncomplete" class="warn">{{ FX_MISSING }}</p>
      <template v-if="tab === 'bars'">
        <p v-if="barsError" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="loadBars(target, seq)">重試</button>
        </p>
        <p v-else-if="!bars" class="muted">載入中…</p>
        <BarChart v-else :bars="bars" :caption="target.title" @pick="pick" />
      </template>

      <div v-else class="list" @scroll="onScroll">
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
        <p v-else-if="!listLoading && !listError" class="muted">沒有支出</p>
        <p v-if="listError" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="loadList(items.length === 0)">重試</button>
        </p>
        <p v-if="listLoading" class="muted">載入中…</p>
      </div>

      <button v-if="target.view" type="button" class="view tap" @click="goView">檢視 ›</button>
    </div>
  </Sheet>
</template>

<style scoped>
.cp { display: flex; flex-direction: column; gap: 12px; min-width: 0; }
.tap { min-height: var(--tap); }
.tabs { align-self: flex-end; display: flex; background: var(--bg-subtle); border-radius: var(--radius-pill); padding: 2px; }
.tabbtn { border: 0; background: transparent; font: inherit; font-size: var(--fs-md); color: var(--text-muted); border-radius: var(--radius-pill); padding: 0 14px; }
.tabbtn[aria-pressed='true'] { background: var(--bg); color: var(--text); font-weight: 600; box-shadow: 0 0 0 1px var(--border); }
.list { max-height: 55dvh; overflow-y: auto; margin: 0 -4px; padding: 0 4px; }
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
.view { align-self: flex-end; border: 0; background: none; font: inherit; font-size: var(--fs-body-sm); font-weight: 600; color: var(--accent); padding: 0 4px; }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; padding: 0; }
.warn { margin: 0; padding: 6px 10px; font-size: var(--fs-md); background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: var(--fs-md); margin: 8px 0 0; }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
