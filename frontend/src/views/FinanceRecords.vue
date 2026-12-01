<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import { formatDateY, todayTaipei } from '../lib/dates'
import { formatMoney, type Currency } from '../lib/money'
import { planRange, rangeParams } from '../lib/recordRange'
import { useManualCreate } from '../lib/manualCreate'
import { showError, showNotice } from '../lib/notice'
import Button from '../components/Button.vue'
import Card from '../components/Card.vue'
import DraftCard from '../components/DraftCard.vue'
import Icon from '../components/Icon.vue'
import ManualFinanceForm, { type FinanceSnapshot } from '../components/ManualFinanceForm.vue'
import Sheet from '../components/Sheet.vue'
import PostedFinanceLine from '../components/PostedFinanceLine.vue'
import RecordBadges from '../components/RecordBadges.vue'

interface Item {
  line_id: string
  event_id: string
  date: string
  amount: string
  currency: Currency
  category_id: string
  category_name: string
  parent_name: string
  item: string
  merchant: string
  note: string
  source_type: string
  // 草稿為尚未確認的紀錄，只會出現在預排列
  status: 'confirmed' | 'draft'
  // 支出才有：標籤與指定扣款的預算
  tag_ids?: string[]
  budget_override_id?: string | null
  // 收入才有：入帳帳戶與配息來源的 ID，沒有時為 null
  account_id?: string | null
  basket_account_id?: string | null
  // 收入才有：入帳帳戶與配息來源的證券帳戶，沒有時為空字串
  account_name?: string
  basket_account_name?: string
}
interface Result {
  items: Item[]
  next: string
  // 合計依幣別分列（台幣在前），不跨幣別相加
  totals: Totals
  // 第一頁且帶預排參數時才有：今天以後的已確認與草稿明細，日期新到舊
  upcoming?: Item[]
}
interface Totals {
  count: number
  by_currency: { currency: Currency; amount: string }[]
}

const PERIODS = [
  { key: 'this', label: '本月' },
  { key: 'last', label: '上月' },
  { key: '3m', label: '近三個月' },
  { key: 'year', label: '今年' },
  { key: 'lastyear', label: '去年' },
  { key: 'all', label: '全部' },
  { key: 'custom', label: '自訂' },
]
// 預排不設上限的期間
const OPEN_ENDED = new Set(['this', '3m', 'year', 'all'])
const SHORTCUTS = PERIODS.filter((p) => p.key === 'last' || p.key === '3m')
const SOURCES: Record<string, string> = { chat: '對話', upload: '上傳', manual: '手動', import: '匯入', recurring: '週期性' }
const WEEKDAYS = ['日', '一', '二', '三', '四', '五', '六']

const pad = (n: number) => String(n).padStart(2, '0')
const monthStart = (y: number, m: number) => `${y}-${pad(m)}-01`
function monthEnd(y: number, m: number): string {
  return `${y}-${pad(m)}-${pad(new Date(Date.UTC(y, m, 0)).getUTCDate())}`
}
// 往前 n 個月的 (年, 月)
function shiftMonth(y: number, m: number, n: number): [number, number] {
  const idx = y * 12 + (m - 1) - n
  return [Math.floor(idx / 12), (idx % 12) + 1]
}

function rangeOf(period: string, custom: { from: string; to: string }): { from: string; to: string } {
  const today = todayTaipei()
  const y = Number(today.slice(0, 4))
  const m = Number(today.slice(5, 7))
  switch (period) {
    case 'this':
      return { from: monthStart(y, m), to: today }
    case 'last': {
      const [ly, lm] = shiftMonth(y, m, 1)
      return { from: monthStart(ly, lm), to: monthEnd(ly, lm) }
    }
    case '3m': {
      const [sy, sm] = shiftMonth(y, m, 2)
      return { from: monthStart(sy, sm), to: today }
    }
    case 'year':
      return { from: `${y}-01-01`, to: today }
    case 'lastyear':
      return { from: `${y - 1}-01-01`, to: `${y - 1}-12-31` }
    case 'custom':
      return custom
    default:
      return { from: '', to: '' }
  }
}

const route = useRoute()
const router = useRouter()
const qs = (k: string) => (typeof route.query[k] === 'string' ? (route.query[k] as string) : '')

// 紀錄種類：消費或收入，存在網址的 k（收入為 k=income）
type Kind = 'expense' | 'income'
const kind = ref<Kind>(qs('k') === 'income' ? 'income' : 'expense')
const KIND_TEXT: Record<Kind, { label: string; endpoint: string; empty: string; search: string; detail: string }> = {
  expense: { label: '消費', endpoint: '/v1/expenses', empty: '這段期間沒有消費紀錄', search: '搜尋品項、店家、備註', detail: '修改支出' },
  income: { label: '收入', endpoint: '/v1/incomes', empty: '這段期間沒有收入紀錄', search: '搜尋備註', detail: '修改收入' },
}
const kindText = computed(() => KIND_TEXT[kind.value])
function pickKind(k: Kind) {
  if (kind.value === k) return
  kind.value = k
  filters.cats = [] // 消費與收入的分類不同，換種類時清掉已選分類
}

const filters = reactive({
  period: PERIODS.some((p) => p.key === qs('p')) ? qs('p') : 'this',
  from: qs('from'),
  to: qs('to'),
  q: qs('q'),
  cats: qs('c') ? qs('c').split(',') : ([] as string[]),
})
const search = ref(filters.q)
let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(search, (v) => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    filters.q = v.trim()
  }, 300)
})

const customInvalid = computed(
  () => filters.period === 'custom' && !!filters.from && !!filters.to && filters.from > filters.to,
)

// 分類（兩層）
interface Group {
  top: { id: string; name: string }
  kids: { id: string; name: string }[]
}
const catalog = useCatalog()
const catList = computed(() =>
  ((kind.value === 'income' ? catalog.income : catalog.expense).data.value ?? []).filter((c) => c.status === 'active' && !c.merged_into),
)
const groups = computed<Group[]>(() => {
  const ids = new Set(catList.value.map((c) => c.id))
  return catList.value
    .filter((c) => !c.parent_id || !ids.has(c.parent_id))
    .map((top) => ({ top, kids: catList.value.filter((c) => c.parent_id === top.id) }))
})
const showCats = ref(false)
// filters.cats 就是送給後端的 id：大類 id（後端會展開成大類＋子類＋已合併分類）或葉節點 id。
// 大類底下的子類全部勾選時收斂成大類 id；沒有子類的大類本身算葉節點。
const parentTicked = (g: Group) => filters.cats.includes(g.top.id)
const kidChecked = (g: Group, id: string) => parentTicked(g) || filters.cats.includes(id)
const groupChecked = (g: Group) => parentTicked(g) || (g.kids.length > 0 && g.kids.every((k) => filters.cats.includes(k.id)))
function toggleGroup(g: Group) {
  const own = new Set([g.top.id, ...g.kids.map((k) => k.id)])
  const rest = filters.cats.filter((id) => !own.has(id))
  filters.cats = groupChecked(g) ? rest : [...rest, g.top.id]
}
function toggleCat(g: Group, id: string) {
  const kids = g.kids.map((k) => k.id)
  // 大類整組勾選時先展開成各子類，再依點選切換
  let cur = parentTicked(g) ? [...filters.cats.filter((x) => x !== g.top.id), ...kids] : [...filters.cats]
  cur = cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id]
  filters.cats = kids.every((k) => cur.includes(k)) ? [...cur.filter((x) => !kids.includes(x)), g.top.id] : cur
}

// 查詢
const items = ref<Item[]>([])
// 預排列：只在第一頁取得，載入更多時不變
const upcoming = ref<Item[]>([])
const next = ref('')
const totals = ref<Totals | null>(null)
const loading = ref(false)
const loaded = ref(false)
const failed = ref(false)
let seq = 0

function params(more: boolean): string {
  const r = rangeOf(filters.period, { from: filters.from, to: filters.to })
  const plan = planRange(r, todayTaipei(), OPEN_ENDED.has(filters.period))
  const p = new URLSearchParams(rangeParams(plan))
  if (filters.cats.length) p.set('category_ids', filters.cats.join(','))
  if (filters.q) p.set('q', filters.q)
  p.set('limit', '50')
  if (more && next.value) p.set('before', next.value)
  return p.toString()
}

async function load(more = false): Promise<void> {
  if (more && (loading.value || !next.value)) return
  const mine = ++seq
  if (customInvalid.value) {
    loading.value = false
    return
  }
  loading.value = true
  try {
    const res = await api<Result>('GET', `${kindText.value.endpoint}?${params(more)}`)
    if (mine !== seq) return
    items.value = more
      ? [...items.value, ...res.items.filter((x) => !items.value.some((y) => y.line_id === x.line_id))]
      : res.items
    if (!more) upcoming.value = res.upcoming ?? []
    next.value = res.next ?? ''
    totals.value = res.totals
    loaded.value = true
    failed.value = false
  } catch (e) {
    if (mine === seq) {
      if (!more) {
        items.value = []
        upcoming.value = []
        next.value = ''
        totals.value = null
        loaded.value = false
      }
      failed.value = true
      showError(e)
    }
  } finally {
    if (mine === seq) loading.value = false
  }
}

function syncQuery() {
  const query: Record<string, string> = {}
  if (kind.value === 'income') query.k = 'income'
  if (filters.period !== 'this') query.p = filters.period
  if (filters.period === 'custom') {
    if (filters.from) query.from = filters.from
    if (filters.to) query.to = filters.to
  }
  if (filters.q) query.q = filters.q
  if (filters.cats.length) query.c = filters.cats.join(',')
  void router.replace({ query })
}

watch(
  () => [kind.value, filters.period, filters.from, filters.to, filters.q, filters.cats.join(',')],
  () => {
    syncQuery()
    void load()
  },
)
void load()

// 小計只加總已載入的列，以 4 位小數定點的 BigInt 運算，不用浮點數
function addMoney(a: bigint, s: string): bigint {
  const m = /^(-?)(\d*)(?:\.(\d*))?$/.exec(s.trim())
  if (!m) return a
  const v = BigInt((m[2] || '0') + (m[3] ?? '').padEnd(4, '0').slice(0, 4))
  return m[1] ? a - v : a + v
}
function fromScaled(v: bigint): string {
  const neg = v < 0n
  const abs = (neg ? -v : v).toString().padStart(5, '0')
  return `${neg ? '-' : ''}${abs.slice(0, -4)}.${abs.slice(-4)}`
}
function weekday(date: string): string {
  return WEEKDAYS[new Date(`${date.slice(0, 10)}T00:00:00Z`).getUTCDay()]
}
// 小計依幣別分別加總（台幣在前），不同幣別不相加；草稿尚未確認，不計入。
// 全部都是草稿時，依草稿的幣別各顯示 0
function subtotalText(rows: Item[]): string {
  const confirmed = rows.filter((x) => x.status !== 'draft')
  const sums = new Map<string, bigint>()
  if (confirmed.length === 0) for (const it of rows) sums.set(it.currency, 0n)
  for (const it of confirmed) sums.set(it.currency, addMoney(sums.get(it.currency) ?? 0n, it.amount))
  return [...sums.entries()]
    .sort(([a], [b]) => (a === 'TWD' ? -1 : b === 'TWD' ? 1 : a.localeCompare(b)))
    .map(([c, v]) => formatMoney(v === 0n ? '0' : fromScaled(v), { currency: c as Currency }))
    .join(' + ')
}
// 消費類型（大類）依設定頁的順序排列；目錄裡找不到的（例如已刪除）排在最後
const topOrder = computed(() => {
  const all = catalog.expense.data.value ?? []
  const order = new Map<string, number>()
  all.filter((c) => !c.parent_id).forEach((c, i) => order.set(c.name, i))
  return order
})
const topName = (it: Item) => it.parent_name || it.category_name
const days = computed(() => {
  const out: { date: string; rows: Item[] }[] = []
  for (const it of [...upcoming.value, ...items.value]) {
    let g = out[out.length - 1]
    if (!g || g.date !== it.date) {
      g = { date: it.date, rows: [] }
      out.push(g)
    }
    g.rows.push(it)
  }
  return out.map((d) => {
    // 支出在當日內依消費類型分組，各組有小計；收入不分組
    const byTop = new Map<string, Item[]>()
    if (kind.value === 'expense') for (const it of d.rows) byTop.set(topName(it), [...(byTop.get(topName(it)) ?? []), it])
    const rank = (n: string) => topOrder.value.get(n) ?? Number.MAX_SAFE_INTEGER
    return {
      date: d.date,
      rows: d.rows,
      subtotal: subtotalText(d.rows),
      groups: [...byTop.entries()]
        .sort(([a], [b]) => rank(a) - rank(b))
        .map(([name, rows]) => ({ name, rows, subtotal: subtotalText(rows) })),
    }
  })
})

// 總合計採後端依幣別分列的結果（涵蓋全部符合條件的明細，不只已載入的頁面），以 + 串接
const totalText = computed(() =>
  (totals.value?.by_currency ?? []).map((t) => formatMoney(t.amount, { currency: t.currency })).join(' + '),
)

const catLabel = (it: Item) => (it.parent_name ? `${it.parent_name}／${it.category_name}` : it.category_name)
// 列表的主標與副標：消費以品項或店家為主；收入以類型為主，副標列帳戶與備註
const title = (it: Item) => (kind.value === 'income' ? catLabel(it) : it.item || it.merchant || '支出')
const subtitle = (it: Item) =>
  kind.value === 'income'
    ? [it.account_name, it.basket_account_name ? `${it.basket_account_name} 配息` : '', it.note].filter(Boolean).join(' · ')
    : catLabel(it)
// 分組後消費類型已在組標題，副標只列子類與店家（品項為主標時）
const groupSubtitle = (it: Item) =>
  [it.parent_name ? it.category_name : '', it.item && it.merchant ? it.merchant : ''].filter(Boolean).join(' · ')

// 各日展開的消費類型，比照飲食紀錄預設收合；重新查詢不清空，已不存在的類型自然不顯示
const openByDay = reactive<Record<string, string[]>>({})
const isOpen = (date: string, name: string) => (openByDay[date] ?? []).includes(name)
function toggleType(date: string, name: string) {
  const cur = openByDay[date] ?? []
  openByDay[date] = cur.includes(name) ? cur.filter((x) => x !== name) : [...cur, name]
}

const isDraft = (it: Item) => it.status === 'draft'
const isUpcoming = (it: Item) => it.date > todayTaipei()

// 明細：草稿開草稿卡，其餘開修改表單
const selected = ref<Item | null>(null)
const selectedDraft = ref<string | null>(null)
const draftOpen = computed({
  get: () => selectedDraft.value !== null,
  set: (v: boolean) => {
    if (!v) selectedDraft.value = null
  },
})
function open(it: Item) {
  if (isDraft(it)) selectedDraft.value = it.event_id
  else selected.value = it
}
// 確認或捨棄後關閉草稿卡；仍是草稿的修改只重新載入，草稿卡保持開啟
function draftChanged(e: { status: string }) {
  if (e.status !== 'draft') selectedDraft.value = null
  void load()
}
const showDetail = computed({
  get: () => selected.value !== null,
  set: (v: boolean) => {
    if (!v) selected.value = null
  },
})
function saved() {
  selected.value = null
  void load()
}
// 表單關閉後確認才成功時重新載入；已離開頁面就不載入
let unmounted = false
function refreshIfMounted() {
  if (!unmounted) void load()
}

// 手動新增：表單隨面板關閉而卸載，但請求照常完成，所以成功後的切換分頁、重新載入與提示由 onSaved 處理，不靠表單的 saved 事件。
// 已儲存的較早內容（stale）由表單顯示自己的提示，晚於這裡的「已新增」而取代它。
const manual = useManualCreate<FinanceSnapshot>({
  onSaved(outcome, _snapshot, event) {
    if (outcome === 'created') showNotice('已新增')
    if (unmounted) return
    // 依伺服器實際儲存的紀錄決定分頁（stale 時不是剛送出的內容）
    const fin = (event?.payload as { finance?: { expenses?: unknown[]; incomes?: unknown[] } } | undefined)?.finance
    const k = fin?.expenses?.length ? 'expense' : fin?.incomes?.length ? 'income' : null
    // 換分頁由 watch 重新載入；同一分頁（或預算、投資）直接重新載入
    if (k && k !== kind.value) pickKind(k)
    else void load()
  },
})
const creating = ref(false)
const createKey = ref(0)
function openCreate() {
  createKey.value++
  creating.value = true
}

// 捲到底自動載入更多
const sentinel = ref<HTMLElement | null>(null)
let observer: IntersectionObserver | undefined
onMounted(() => {
  if (typeof IntersectionObserver === 'undefined' || !sentinel.value) return
  observer = new IntersectionObserver((entries) => {
    if (entries.some((e) => e.isIntersecting)) void load(true)
  })
  observer.observe(sentinel.value)
})
onBeforeUnmount(() => {
  unmounted = true
  clearTimeout(searchTimer)
  observer?.disconnect()
})
</script>

<template>
  <section class="page">
    <div class="head">
      <h1 class="h1">紀錄</h1>
      <button type="button" class="add tap" aria-label="新增財務紀錄" @click="openCreate"><Icon name="plus" /></button>
    </div>
    <div class="seg" role="group" aria-label="紀錄種類">
      <button
        v-for="k in (['expense', 'income'] as const)"
        :key="k"
        type="button"
        class="chip"
        :class="{ on: kind === k }"
        :aria-pressed="kind === k"
        :data-testid="`kind-${k}`"
        @click="pickKind(k)"
      >
        {{ KIND_TEXT[k].label }}
      </button>
    </div>

    <div class="filters">
      <div class="chips" role="group" aria-label="期間">
        <button
          v-for="p in PERIODS"
          :key="p.key"
          type="button"
          class="chip"
          :class="{ on: filters.period === p.key }"
          :aria-pressed="filters.period === p.key"
          @click="filters.period = p.key"
        >
          {{ p.label }}
        </button>
      </div>
      <div v-if="filters.period === 'custom'" class="custom">
        <input v-model="filters.from" type="date" aria-label="起始日期" />
        <span>～</span>
        <input v-model="filters.to" type="date" aria-label="結束日期" />
      </div>
      <p v-if="customInvalid" class="err" role="alert">起始日期不能晚於結束日期</p>
      <div class="row">
        <input v-model="search" type="search" class="search" :placeholder="kindText.search" aria-label="搜尋" />
        <button type="button" class="chip" :class="{ on: filters.cats.length > 0 }" :aria-expanded="showCats" @click="showCats = !showCats">
          分類{{ filters.cats.length ? `（${filters.cats.length}）` : '' }}
        </button>
      </div>
      <div v-if="showCats" class="cats" data-testid="cat-panel">
        <div v-for="g in groups" :key="g.top.id" class="grp">
          <label class="cat top">
            <input type="checkbox" :checked="groupChecked(g)" @change="toggleGroup(g)" />
            {{ g.top.name }}
          </label>
          <label v-for="k in g.kids" :key="k.id" class="cat kid">
            <input type="checkbox" :checked="kidChecked(g, k.id)" @change="toggleCat(g, k.id)" />
            {{ k.name }}
          </label>
        </div>
        <button v-if="filters.cats.length" type="button" class="clear" @click="filters.cats = []">清除分類</button>
      </div>
    </div>

    <p v-if="totals" class="summary" data-testid="summary">共 {{ totals.count }} 筆<template v-if="totalText"> · 合計 {{ totalText }}</template></p>

    <p v-if="failed && items.length === 0 && upcoming.length === 0" class="empty" role="alert">載入失敗，請稍後再試</p>

    <div v-if="loaded && items.length === 0 && upcoming.length === 0" class="empty" data-testid="empty-state">
      <p>{{ kindText.empty }}</p>
      <div class="shortcuts">
        <button v-for="p in SHORTCUTS" :key="p.key" type="button" class="chip" @click="filters.period = p.key">{{ p.label }}</button>
      </div>
    </div>

    <Card v-for="d in days" :key="d.date" class="day">
      <div class="dhead" data-testid="day-head">
        <span>{{ formatDateY(d.date) }}（{{ weekday(d.date) }}）</span>
        <span>{{ d.rows.length }} 筆</span>
      </div>
      <table class="dtab" :aria-label="`${kindText.label}紀錄 ${formatDateY(d.date)}`">
        <thead>
          <tr>
            <th scope="col">{{ kind === 'expense' ? '類型' : '項目' }}</th>
            <th scope="col" class="num">金額</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="g in d.groups" :key="g.name">
            <tr class="ghead" :aria-label="g.name" data-testid="type-group" @click="toggleType(d.date, g.name)">
              <td class="first">
                <button type="button" class="cellbtn" :aria-expanded="isOpen(d.date, g.name)" @click.stop="toggleType(d.date, g.name)">
                  <span class="name">{{ g.name }}</span>
                  <span class="cnt">{{ g.rows.length }}</span>
                  <Icon name="forward" size="sm" class="chev" :class="{ on: isOpen(d.date, g.name) }" />
                </button>
              </td>
              <td class="num">{{ g.subtotal }}</td>
            </tr>
            <template v-if="isOpen(d.date, g.name)">
              <tr v-for="it in g.rows" :key="it.line_id" class="rec" data-testid="record" :data-draft="isDraft(it) || undefined" @click="open(it)">
                <td class="first">
                  <button type="button" class="cellbtn main" @click.stop="open(it)">
                    <span class="line">
                      <span class="name">{{ title(it) }}</span>
                      <RecordBadges :upcoming="isUpcoming(it)" :draft="isDraft(it)" />
                    </span>
                    <span v-if="groupSubtitle(it)" class="sub">{{ groupSubtitle(it) }}</span>
                  </button>
                </td>
                <td class="num">{{ formatMoney(it.amount, { currency: it.currency }) }}</td>
              </tr>
            </template>
          </template>
          <template v-if="!d.groups.length">
            <tr v-for="it in d.rows" :key="it.line_id" class="rec" data-testid="record" :data-draft="isDraft(it) || undefined" @click="open(it)">
              <td class="first">
                <button type="button" class="cellbtn main" @click.stop="open(it)">
                  <span class="line">
                    <span class="name">{{ title(it) }}</span>
                    <RecordBadges :upcoming="isUpcoming(it)" :draft="isDraft(it)" />
                  </span>
                  <span v-if="subtitle(it)" class="sub">{{ subtitle(it) }}</span>
                </button>
              </td>
              <td class="num">{{ formatMoney(it.amount, { currency: it.currency }) }}</td>
            </tr>
          </template>
          <tr class="sum" data-testid="day-total">
            <td class="first">當日合計</td>
            <td class="num">{{ d.subtotal }}</td>
          </tr>
        </tbody>
      </table>
    </Card>

    <div ref="sentinel" class="sentinel" />
    <div v-if="next" class="more">
      <Button variant="secondary" :disabled="loading" @click="load(true)">載入更多</Button>
    </div>

    <Sheet v-model="showDetail" :title="kindText.detail">
      <PostedFinanceLine
        v-if="selected"
        :key="selected.line_id"
        :kind="kind"
        :line="selected"
        :source-label="SOURCES[selected.source_type] ?? selected.source_type"
        :summary="title(selected)"
        :refresh="refreshIfMounted"
        @saved="saved"
        @cancel="selected = null"
      />
    </Sheet>

    <Sheet v-model="draftOpen" title="草稿">
      <DraftCard v-if="selectedDraft" :event-id="selectedDraft" @changed="draftChanged" />
    </Sheet>

    <Sheet v-model="creating" title="新增財務紀錄">
      <ManualFinanceForm
        :key="createKey"
        :initial-kind="kind"
        :manual="manual"
        @saved="creating = false"
        @cancel="creating = false"
      />
    </Sheet>
  </section>
</template>

<style scoped>
.page {
  padding: 20px var(--gutter);
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.h1 {
  font-size: var(--fs-2xl);
  font-weight: 700;
}
.tap {
  min-width: var(--tap);
  min-height: var(--tap);
}
.add {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 0;
  background: none;
  color: var(--accent);
  cursor: pointer;
}
.filters {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.seg { display: flex; gap: 8px; }
.chips {
  display: flex;
  gap: 6px;
  overflow-x: auto;
}
.chip {
  flex: none;
  min-height: 36px;
  padding: 0 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-tag);
  background: transparent;
  color: var(--text);
}
.chip.on {
  border-color: currentColor;
  font-weight: 700;
}
.row,
.custom {
  display: flex;
  gap: 8px;
  align-items: center;
}
.search {
  flex: 1;
  min-height: 36px;
  min-width: 0;
}
.cats {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-height: 40dvh;
  overflow-y: auto;
  padding: 8px 0;
}
.cat {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 32px;
}
.cat.top {
  font-weight: 700;
}
.cat.kid {
  padding-left: 24px;
}
.clear {
  align-self: flex-start;
  border: 0;
  background: transparent;
  color: var(--text-muted);
  text-decoration: underline;
}
.err {
  color: var(--danger);
  font-size: var(--fs-md);
}
.summary {
  color: var(--text-muted);
  font-size: var(--fs-body-sm);
}
.shortcuts {
  display: flex;
  justify-content: center;
  gap: 8px;
  margin-top: 8px;
}
.empty {
  color: var(--text-muted);
  text-align: center;
  padding: 24px 0;
}
.dhead {
  display: flex;
  justify-content: space-between;
  font-size: var(--fs-md);
  color: var(--text-muted);
  padding-bottom: 6px;
}
/* 每日表格：字級、列高、分隔線比照飲食紀錄的表格（FrozenTable） */
.dtab {
  width: 100%;
  border-collapse: separate;
  border-spacing: 0;
  font-size: var(--fs-body-sm);
}
.dtab th,
.dtab td {
  height: 2.6em;
  padding: 0 10px;
  text-align: right;
  border-bottom: 1px solid var(--border);
}
.dtab th {
  font-size: var(--fs-xs);
  font-weight: 600;
  color: var(--text-muted);
}
/* 首欄吃掉剩餘寬度，過長的名稱省略而不撐寬表格 */
.dtab .first,
.dtab th:first-child {
  width: 100%;
  max-width: 0;
  text-align: left;
}
.ghead,
.rec {
  cursor: pointer;
}
.ghead td {
  font-weight: 600;
}
.sum td {
  font-weight: 700;
}
.cellbtn {
  display: flex;
  align-items: center;
  gap: 4px;
  width: 100%;
  min-width: 0;
  padding: 4px 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.cellbtn.main {
  flex-direction: column;
  align-items: stretch;
  gap: 0;
}
.cnt {
  flex: none;
  color: var(--text-muted);
  font-weight: 400;
}
.chev {
  flex: none;
  color: var(--text-muted);
  transition: transform 0.15s;
}
.chev.on {
  transform: rotate(90deg);
}
.line {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
/* 草稿只讓名稱、副標與金額變淡，標記維持原色，比照飲食紀錄的表格（MealDayTable） */
tr[data-draft] .name,
tr[data-draft] .sub,
tr[data-draft] td.num {
  opacity: 0.55;
}
.name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.sub {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--fs-sm);
  color: var(--text-muted);
}
.num {
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.more {
  display: flex;
  justify-content: center;
}
.sentinel {
  height: 1px;
}
</style>
