<script setup lang="ts">
import { computed, inject, ref } from 'vue'
import { useCachedResource } from '../../lib/useCachedResource'
import { useCatalog } from '../../lib/catalog'
import { todayTaipei, formatDate, addDays, monthsAgo } from '../../lib/dates'
import { formatMoney, sumMoney } from '../../lib/money'
import Card from '../Card.vue'
import Icon from '../Icon.vue'
import LineChart from '../LineChart.vue'

type Source = 'import' | 'computed' | 'live'
// 某一天的淨值：有快照時讀快照（snapshot），否則即時計算（live）；available 為 false 代表那天沒有資料。
// 即時計算的一個帳戶：amount 為帳戶幣別，amount_twd 為台幣；缺價格或匯率時為 null。
interface NwLine { account_id: string; name: string; type: string; currency: string; amount: string | null; amount_twd: string | null; as_of_date: string }
interface NetWorth {
  available: boolean; source: Source | ''; net_worth: string; incomplete: boolean
  excluded: { draft_count: number }
  snapshot?: { date: string; source: Source; items?: { label: string; amount_twd: string }[] }
  live?: { total_assets: string; total_liabilities: string; missing: string[]; assets?: NwLine[]; liabilities?: NwLine[] }
}
interface Series {
  points: { date: string; net_worth: string; incomplete: boolean; source: Source }[]
  excluded: { draft_count: number }
}

const today = todayTaipei()
const goTab = inject<(t: 'inv') => void>('overviewGoTab', () => undefined)

// 走勢區間：day 約 30 點、week 約 13 點、month 其餘；後端每點約 40ms，所以不要選太密的組合
type RangeKey = '1m' | '3m' | '1y' | '3y' | 'all'
const ranges: { key: RangeKey; label: string }[] = [
  { key: '1m', label: '近一月' },
  { key: '3m', label: '近三月' },
  { key: '1y', label: '近一年' },
  { key: '3y', label: '近三年' },
  { key: 'all', label: '全部' },
]
const rangeKey = ref<RangeKey>('1y')
// 「全部」不帶 from：後端從最早快照日期起算，沒有快照時從一年前起算
function seriesQuery(k: RangeKey): { from: string | null; interval: 'day' | 'week' | 'month' } {
  switch (k) {
    case '1m': return { from: addDays(today, -29), interval: 'day' }
    case '3m': return { from: monthsAgo(today, 3), interval: 'week' }
    case '1y': return { from: monthsAgo(today, 12), interval: 'month' }
    case '3y': return { from: monthsAgo(today, 36), interval: 'month' }
    default: return { from: null, interval: 'month' }
  }
}

const netWorth = useCachedResource<NetWorth>(() => `/v1/reports/net-worth?as_of=${today}`)
// 區間經由快取：查過的區間切回時不重新查詢
const series = useCachedResource<Series>(() => {
  const { from, interval } = seriesQuery(rangeKey.value)
  const fromQ = from ? `from=${from}&` : ''
  return `/v1/reports/net-worth/series?${fromQ}to=${today}&interval=${interval}`
})
// 走勢預設顯示；收合只是隱藏，不丟掉已載入的資料
const showTrend = ref(true)

const chartPoints = computed(() =>
  (series.data.value?.points ?? []).filter((p) => !p.incomplete).map((p) => ({ date: p.date, value: p.net_worth, source: p.source })),
)

// 帳戶明細頁：非證券帳戶，或帳戶模式的證券帳戶才有；持股模式改切到投資組合分頁
const catalog = useCatalog()
function accountLink(id: string): string | null {
  const a = (catalog.accounts.data.value ?? []).find((x) => x.id === id)
  if (!a) return null
  return a.type !== 'brokerage' || a.basket_mode === 'account' ? `/accounts/${encodeURIComponent(id)}` : null
}
function isHoldings(id: string): boolean {
  const a = (catalog.accounts.data.value ?? []).find((x) => x.id === id)
  return a?.type === 'brokerage' && a.basket_mode !== 'account'
}

// 依帳戶類型固定順序分組並小計（資產類型在前、負債類型在後）；同類型內沿用後端的自訂順序
const TYPE_LABELS: Record<string, string> = { cash: '現金存款', brokerage: '證券', valued_asset: '估值資產', loan: '貸款', credit_card: '信用卡' }
const TYPE_ORDER = ['cash', 'brokerage', 'valued_asset', 'loan', 'credit_card']
function groupLines(lines: NwLine[]) {
  return TYPE_ORDER.map((type) => {
    const items = lines.filter((l) => l.type === type)
    return { type, label: TYPE_LABELS[type], items, subtotal: sumMoney(items.map((l) => l.amount_twd ?? '0')) }
  }).filter((g) => g.items.length > 0)
}
const groups = computed(() => {
  const live = netWorth.data.value?.live
  return live ? groupLines([...(live.assets ?? []), ...(live.liabilities ?? [])]) : []
})
const lineAmount = (l: NwLine) => (l.amount_twd === null ? '—（缺價格或匯率）' : formatMoney(l.amount_twd))
// 美元帳戶在台幣金額下方以小字顯示原幣
const lineOrig = (l: NwLine) => (l.currency === 'USD' && l.amount !== null ? formatMoney(l.amount, { currency: 'USD' }) : '')

const snapshotText = computed(() => {
  const s = netWorth.data.value?.snapshot
  if (!s) return ''
  return `${s.source === 'import' ? 'Excel 匯入的月底數字' : '月底快照'}（${formatDate(s.date)}）`
})

const nwMissing = computed(() => {
  const d = netWorth.data.value
  if (!d?.incomplete || !d.live) return ''
  return `資料不完整：缺 ${d.live.missing.map((s) => (s === 'USDTWD' ? '美元匯率' : s)).join('、')}`
})
const nwDrafts = computed(
  () => netWorth.data.value?.excluded.draft_count || series.data.value?.excluded.draft_count || 0,
)
const hasList = computed(() => {
  const d = netWorth.data.value
  return !!d?.available && (!!d.live || !!d.snapshot)
})
</script>

<template>
  <div class="stack">
    <Card>
      <div class="label">淨值</div>
      <p v-if="netWorth.error.value" class="err" role="alert">
        載入失敗 <button class="link tap" type="button" @click="netWorth.reload()">重試</button>
      </p>
      <p v-else-if="netWorth.data.value && !netWorth.data.value.available" class="muted">這天沒有淨值資料</p>
      <template v-else-if="netWorth.data.value">
        <div class="big" data-testid="nw-headline">{{ formatMoney(netWorth.data.value.net_worth) }}</div>
        <div v-if="netWorth.data.value.live" class="split">
          <span>資產 {{ formatMoney(netWorth.data.value.live.total_assets) }}</span>
          <span>負債 {{ formatMoney(netWorth.data.value.live.total_liabilities) }}</span>
        </div>
        <p v-else-if="snapshotText" class="muted">{{ snapshotText }}</p>
        <p v-if="nwMissing" class="warn">{{ nwMissing }}<span class="partial">不含缺漏項目</span></p>
      </template>
      <p v-else class="muted">載入中…</p>

      <div v-if="showTrend" data-testid="trend">
        <div class="ranges" role="group" aria-label="走勢區間">
          <button
            v-for="r in ranges"
            :key="r.key"
            type="button"
            class="chip tap"
            :aria-pressed="rangeKey === r.key"
            @click="rangeKey = r.key"
          >{{ r.label }}</button>
        </div>
        <p v-if="series.error.value" class="err" role="alert" data-testid="series-error">
          走勢載入失敗 <button class="link tap" type="button" @click="series.reload()">重試</button>
        </p>
        <p v-else-if="!series.data.value" class="muted" role="status" data-testid="series-loading">載入中…</p>
        <LineChart v-else :points="chartPoints" label="淨值走勢" />
      </div>
      <button class="link tap" type="button" data-testid="trend-toggle" :aria-expanded="showTrend" @click="showTrend = !showTrend">
        {{ showTrend ? '收合走勢' : '顯示走勢' }}
      </button>
      <p v-if="nwDrafts > 0" class="muted">另有 {{ nwDrafts }} 筆草稿未計入</p>
    </Card>

    <Card v-if="hasList" data-testid="nw-list">
      <template v-if="netWorth.data.value?.live">
        <div v-for="g in groups" :key="g.type" class="group">
          <div class="gtitle row-text" data-testid="group-title">
            <span class="gname">{{ g.label }}</span>
            <span class="num">{{ formatMoney(g.subtotal) }}</span>
          </div>
          <template v-for="l in g.items" :key="l.account_id">
            <button
              v-if="isHoldings(l.account_id)"
              type="button"
              class="acc indent"
              data-testid="account-row"
              @click="goTab('inv')"
            >
              <span class="aname row-text">{{ l.name }}</span>
              <span class="amt">
                <span class="num row-text" data-testid="amount">{{ lineAmount(l) }}</span>
                <span v-if="lineOrig(l)" class="orig num" data-testid="orig">{{ lineOrig(l) }}</span>
              </span>
              <Icon name="forward" size="sm" class="chev" />
            </button>
            <RouterLink
              v-else-if="accountLink(l.account_id)"
              :to="accountLink(l.account_id)!"
              class="acc indent"
              data-testid="account-row"
            >
              <span class="aname row-text">{{ l.name }}</span>
              <span class="amt">
                <span class="num row-text" data-testid="amount">{{ lineAmount(l) }}</span>
                <span v-if="lineOrig(l)" class="orig num" data-testid="orig">{{ lineOrig(l) }}</span>
              </span>
              <Icon name="forward" size="sm" class="chev" />
            </RouterLink>
            <div v-else class="acc indent" data-testid="account-row">
              <span class="aname row-text">{{ l.name }}</span>
              <span class="amt">
                <span class="num row-text" data-testid="amount">{{ lineAmount(l) }}</span>
                <span v-if="lineOrig(l)" class="orig num" data-testid="orig">{{ lineOrig(l) }}</span>
              </span>
            </div>
          </template>
        </div>
      </template>
      <template v-else-if="netWorth.data.value?.snapshot">
        <div v-for="it in netWorth.data.value.snapshot.items ?? []" :key="it.label" class="acc static row-text" data-testid="snapshot-item">
          <span class="aname">{{ it.label }}</span><span class="num">{{ formatMoney(it.amount_twd) }}</span>
        </div>
        <p class="muted">月底快照只有組成項目，沒有各帳戶明細。</p>
      </template>
    </Card>
  </div>
</template>

<style scoped>
.stack { display: flex; flex-direction: column; gap: 12px; }
.label { font-size: var(--fs-md); color: var(--text-muted); }
.big { font-size: var(--fs-display); font-weight: 700; font-variant-numeric: tabular-nums; letter-spacing: -0.01em; }
.split { display: flex; gap: 16px; font-size: var(--fs-md); color: var(--text-muted); font-variant-numeric: tabular-nums; margin-top: 4px; }
.ranges { display: flex; gap: 6px; margin: 12px 0 4px; flex-wrap: wrap; }
.chip { padding: 0 12px; border: 1px solid var(--border-strong); border-radius: var(--radius-tag); background: var(--bg); color: var(--text); font: inherit; font-size: var(--fs-md); cursor: pointer; }
.chip[aria-pressed='true'] { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
.link { display: inline-flex; align-items: center; background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.row-text { font-size: var(--fs-body); }
.group + .group .gtitle { padding-top: 18px; }
.gtitle { display: flex; justify-content: space-between; gap: 12px; padding: 4px 0 6px; font-weight: 600; border-bottom: 1px solid var(--border); }
.acc { display: flex; align-items: center; gap: 8px; width: 100%; min-height: var(--tap); padding: 8px 0; border: 0; background: none; color: inherit; font: inherit; text-align: left; text-decoration: none; cursor: pointer; }
.acc.static { justify-content: space-between; cursor: default; }
div.acc { cursor: default; }
.indent { padding-left: 12px; }
.aname { flex: 1; min-width: 0; font-weight: 400; }
.amt { display: flex; flex-direction: column; align-items: flex-end; }
.orig { font-size: var(--fs-sm); color: var(--text-muted); }
.num { font-variant-numeric: tabular-nums; }
.chev { color: var(--text-muted); flex-shrink: 0; }
.warn { margin: 6px 0 0; padding: 6px 10px; font-size: var(--fs-md); background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.partial { margin-left: 8px; font-size: var(--fs-sm); color: var(--text-muted); }
.err { color: var(--danger); font-size: var(--fs-md); margin: 6px 0 0; }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
