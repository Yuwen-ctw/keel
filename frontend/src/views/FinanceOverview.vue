<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import { useResource } from '../lib/useResource'
import { todayTaipei, formatDate, addDays, monthsAgo } from '../lib/dates'
import { formatMoney, formatPercent, sumMoney, type Currency } from '../lib/money'
import Card from '../components/Card.vue'
import LineChart from '../components/LineChart.vue'

interface AssetLine { account_id: string; name: string; amount: string | null; as_of_date: string }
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
// 未分配依幣別分列（台幣在前）；total_twd 為各幣別換算成台幣後的合計，fx 為換算用的美元匯率（只有台幣時為 null）。
interface UnallocatedRow { currency: Currency; cash: string; credit_card: string; budget_total: string; amount: string }
interface Unallocated {
  by_currency: UnallocatedRow[]; total_twd: string; fx: { value: string; date: string; source: string } | null
  accounts: AssetLine[]; incomplete: boolean; missing_fx?: boolean; excluded: { draft_count: number }
}
interface Basket {
  account_id: string; name: string; currency: string
  total_value: string | null; return_rate: string | null; xirr: string | null
}
interface Summary {
  baskets: Basket[]; total_value_twd: string | null; equity_ratio: string | null; bond_ratio: string | null
  incomplete: boolean; missing_prices: string[]; missing_fx: boolean; excluded: { draft_count: number }
}
interface Budgets { budgets: { budget_id: string; name: string; currency?: Currency; balance: string; month_in: string; month_out: string }[]; excluded: { draft_count: number } }

const today = todayTaipei()

// 帳戶明細頁：非證券帳戶，或帳戶模式的證券帳戶才有（持股模式沒有餘額快照）
const catalog = useCatalog()
function accountLink(id: string): string | null {
  const a = (catalog.accounts.data.value ?? []).find((x) => x.id === id)
  if (!a) return null
  return a.type !== 'brokerage' || a.basket_mode === 'account' ? `/accounts/${encodeURIComponent(id)}` : null
}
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

const netWorth = useResource(() => api<NetWorth>('GET', `/v1/reports/net-worth?as_of=${today}`))
const series = useResource(() => {
  const { from, interval } = seriesQuery(rangeKey.value)
  const fromQ = from ? `from=${from}&` : ''
  return api<Series>('GET', `/v1/reports/net-worth/series?${fromQ}to=${today}&interval=${interval}`)
})
function pickRange(k: RangeKey) {
  if (k === rangeKey.value) return
  rangeKey.value = k
  void series.reload()
}
const unallocated = useResource(() => api<Unallocated>('GET', `/v1/reports/unallocated?as_of=${today}`))
const summary = useResource(() => api<Summary>('GET', `/v1/investments/summary?as_of=${today}`))
const budgets = useResource(() => api<Budgets>('GET', `/v1/reports/budgets?as_of=${today}&month=${today.slice(0, 7)}`))

const chartPoints = computed(() =>
  (series.data.value?.points ?? []).filter((p) => !p.incomplete).map((p) => ({ date: p.date, value: p.net_worth, source: p.source })),
)
// 資產組成：即時計算時依帳戶類型分組並小計；讀快照的日子列出快照的組成項目。
const TYPE_LABELS: Record<string, string> = { cash: '現金存款', brokerage: '證券', valued_asset: '估值資產', loan: '貸款', credit_card: '信用卡' }
const TYPE_ORDER = ['cash', 'brokerage', 'valued_asset', 'loan', 'credit_card']
const showParts = ref(false)
function groupLines(lines: NwLine[]) {
  return TYPE_ORDER.map((type) => {
    const items = lines.filter((l) => l.type === type)
    return { type, label: TYPE_LABELS[type], items, subtotal: sumMoney(items.map((l) => l.amount_twd ?? '0')) }
  }).filter((g) => g.items.length > 0)
}
const parts = computed(() => {
  const live = netWorth.data.value?.live
  if (!live) return null
  return {
    assets: groupLines(live.assets ?? []), liabilities: groupLines(live.liabilities ?? []),
    totalAssets: live.total_assets, totalLiabilities: live.total_liabilities,
  }
})
const lineAmount = (l: NwLine) => {
  if (l.amount_twd === null) return '—（缺價格或匯率）'
  if (l.currency === 'USD' && l.amount !== null) return `${formatMoney(l.amount, { currency: 'USD' })} → ${formatMoney(l.amount_twd)}`
  return formatMoney(l.amount_twd)
}

const snapshotText = computed(() => {
  const s = netWorth.data.value?.snapshot
  if (!s) return ''
  return `${s.source === 'import' ? 'Excel 匯入的月底數字' : '月底快照'}（${formatDate(s.date)}）`
})

function missingText(items: string[], fx = false): string {
  const names = items.map((s) => (s === 'USDTWD' ? '美元匯率' : s))
  if (fx && !names.includes('美元匯率')) names.push('美元匯率')
  return `資料不完整：缺 ${names.join('、')}`
}
const nwMissing = computed(() => {
  const d = netWorth.data.value
  if (!d?.incomplete || !d.live) return ''
  return missingText(d.live.missing)
})
const invMissing = computed(() => {
  const d = summary.data.value
  return d?.incomplete ? missingText(d.missing_prices, d.missing_fx) : ''
})
const nwDrafts = computed(
  () => netWorth.data.value?.excluded.draft_count || series.data.value?.excluded.draft_count || 0,
)

const isOver = (s: string) => s.startsWith('-')
// 計算方式表格的減項：把正數金額顯示為負數（0 仍為 0）。
const negate = (s: string) => (s.startsWith('-') ? s.slice(1) : '-' + s)
const showTotal = computed(() => (unallocated.data.value?.by_currency ?? []).some((r) => r.currency !== 'TWD'))
const missingBalance = computed(() => (unallocated.data.value?.accounts ?? []).some((a) => a.amount === null))
const CURRENCY_NAMES: Record<string, string> = { TWD: '台幣', USD: '美元' }

const showHow = ref(false)
const money = (s: string | null) => (s === null ? '—' : formatMoney(s))
// 只顯示股票比重，債券比重即其餘部分；兩個數字並列時最大字體的半欄放不下
const equityText = computed(() => {
  const r = summary.data.value?.equity_ratio
  return r == null ? '—' : formatPercent(r)
})
</script>

<template>
  <section class="page">
    <header class="head">
      <h1 class="title">總覽</h1>
      <span class="date">{{ today.replaceAll('-', '/') }}</span>
    </header>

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
          <button class="link tap" type="button" data-testid="nw-parts-toggle" :aria-expanded="showParts" @click="showParts = !showParts">
            {{ showParts ? '收合明細' : '資產負債明細' }}
          </button>
          <div v-if="showParts" class="parts" data-testid="nw-parts">
            <template v-if="parts">
              <section v-for="side in [{ key: 'a', title: '資產', total: parts.totalAssets, groups: parts.assets }, { key: 'l', title: '負債', total: parts.totalLiabilities, groups: parts.liabilities }]" :key="side.key">
                <div class="prow ptitle"><span>{{ side.title }}</span><span>{{ formatMoney(side.total) }}</span></div>
                <div v-for="g in side.groups" :key="g.type" class="pgroup">
                  <div class="prow pgname"><span>{{ g.label }}</span><span>{{ formatMoney(g.subtotal) }}</span></div>
                  <div v-for="l in g.items" :key="l.account_id" class="prow pitem">
                    <span><RouterLink v-if="accountLink(l.account_id)" :to="accountLink(l.account_id)!" class="alink">{{ l.name }}</RouterLink><template v-else>{{ l.name }}</template><span class="pdate">{{ l.as_of_date ? formatDate(l.as_of_date) : '尚未更新' }}</span></span>
                    <span>{{ lineAmount(l) }}</span>
                  </div>
                </div>
                <p v-if="side.groups.length === 0" class="muted">（無）</p>
              </section>
            </template>
            <template v-else-if="netWorth.data.value.snapshot">
              <div v-for="it in netWorth.data.value.snapshot.items ?? []" :key="it.label" class="prow pitem">
                <span>{{ it.label }}</span><span>{{ formatMoney(it.amount_twd) }}</span>
              </div>
              <p class="muted">月底快照只有組成項目，沒有各帳戶明細。</p>
            </template>
          </div>
          <p v-if="nwMissing" class="warn">{{ nwMissing }}<span class="partial">不含缺漏項目</span></p>
        </template>
        <p v-else class="muted">載入中…</p>
        <div class="ranges" role="group" aria-label="走勢區間">
          <button
            v-for="r in ranges"
            :key="r.key"
            type="button"
            class="chip tap"
            :aria-pressed="rangeKey === r.key"
            @click="pickRange(r.key)"
          >{{ r.label }}</button>
        </div>
        <p v-if="series.error.value" class="err" role="alert" data-testid="series-error">
          走勢載入失敗 <button class="link tap" type="button" @click="series.reload()">重試</button>
        </p>
        <p v-else-if="series.loading.value" class="muted" role="status" data-testid="series-loading">載入中…</p>
        <LineChart v-else :points="chartPoints" label="淨值走勢" />
        <p v-if="nwDrafts > 0" class="muted">另有 {{ nwDrafts }} 筆草稿未計入</p>
      </Card>

      <Card>
        <div class="row">
          <div class="label">未分配資金</div>
          <button class="link tap" type="button" :aria-expanded="showHow" @click="showHow = !showHow">計算方式</button>
        </div>
        <p v-if="unallocated.error.value" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="unallocated.reload()">重試</button>
        </p>
        <template v-else-if="unallocated.data.value">
          <div class="row">
            <div class="amounts">
              <div v-for="r in unallocated.data.value.by_currency" :key="r.currency" class="mid" data-testid="un-amount">{{ formatMoney(r.amount, { currency: r.currency }) }}</div>
            </div>
            <ul class="updates">
              <li v-for="a in unallocated.data.value.accounts" :key="a.account_id">
                <RouterLink v-if="accountLink(a.account_id)" :to="accountLink(a.account_id)!" class="alink">{{ a.name }}</RouterLink><template v-else>{{ a.name }}</template>{{ a.as_of_date ? `更新 ${formatDate(a.as_of_date)}` : '尚未更新' }}
              </li>
            </ul>
          </div>
          <p v-if="showTotal" class="muted" data-testid="un-total">
            台幣約當合計 {{ formatMoney(unallocated.data.value.total_twd) }}<template v-if="unallocated.data.value.fx">（美元匯率 {{ unallocated.data.value.fx.date }}）</template>
          </p>
          <div v-if="showHow" class="how" data-testid="un-how">
            <table class="rates calc">
              <thead>
                <tr>
                  <th scope="col">項目</th>
                  <th v-for="r in unallocated.data.value.by_currency" :key="r.currency" scope="col">{{ CURRENCY_NAMES[r.currency] ?? r.currency }}</th>
                </tr>
              </thead>
              <tbody>
                <tr>
                  <th scope="row">現金帳戶餘額</th>
                  <td v-for="r in unallocated.data.value.by_currency" :key="r.currency">{{ formatMoney(r.cash, { currency: r.currency }) }}</td>
                </tr>
                <tr>
                  <th scope="row">減：信用卡應付帳款</th>
                  <td v-for="r in unallocated.data.value.by_currency" :key="r.currency">{{ formatMoney(negate(r.credit_card), { currency: r.currency }) }}</td>
                </tr>
                <tr>
                  <th scope="row">減：預算餘額合計</th>
                  <td v-for="r in unallocated.data.value.by_currency" :key="r.currency">{{ formatMoney(negate(r.budget_total), { currency: r.currency }) }}</td>
                </tr>
                <tr class="total">
                  <th scope="row">未分配資金</th>
                  <td v-for="r in unallocated.data.value.by_currency" :key="r.currency">{{ formatMoney(r.amount, { currency: r.currency }) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-if="missingBalance" class="warn">部分帳戶無餘額</p>
          <p v-if="unallocated.data.value.missing_fx" class="warn">缺少匯率，部分外幣未換算</p>
          <p v-if="unallocated.data.value.incomplete && !missingBalance && !unallocated.data.value.missing_fx" class="warn">資料不完整<span class="partial">不含缺漏項目</span></p>
          <p v-if="unallocated.data.value.excluded.draft_count > 0" class="muted">
            另有 {{ unallocated.data.value.excluded.draft_count }} 筆草稿未計入
          </p>
        </template>
        <p v-else class="muted">載入中…</p>
      </Card>

      <Card>
        <div class="row">
          <h2 class="h2">投資</h2>
          <RouterLink to="/investments" class="link tap" data-testid="inv-detail">查看明細</RouterLink>
        </div>
        <p v-if="summary.error.value" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="summary.reload()">重試</button>
        </p>
        <template v-else-if="summary.data.value">
          <div class="grid">
            <div class="metric"><span class="mlabel">總市值</span><span class="mval">{{ money(summary.data.value.total_value_twd) }}</span></div>
            <div class="metric"><span class="mlabel">股票比重</span><span class="mval" data-testid="equity-ratio">{{ equityText }}</span></div>
          </div>
          <table v-if="summary.data.value.baskets.length" class="rates">
            <thead><tr><th scope="col">籃子</th><th scope="col">報酬率（含息）</th><th scope="col">XIRR</th></tr></thead>
            <tbody>
              <tr v-for="b in summary.data.value.baskets" :key="b.account_id">
                <th scope="row">{{ b.name }}</th>
                <td>{{ formatPercent(b.return_rate) }}</td>
                <td>{{ formatPercent(b.xirr) }}</td>
              </tr>
            </tbody>
          </table>
          <p v-if="invMissing" class="warn">{{ invMissing }}</p>
          <p v-if="summary.data.value.excluded.draft_count > 0" class="muted">
            另有 {{ summary.data.value.excluded.draft_count }} 筆草稿未計入
          </p>

        </template>
        <p v-else class="muted">載入中…</p>
      </Card>

      <Card>
        <h2 class="h2">預算餘額</h2>
        <p v-if="budgets.error.value" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="budgets.reload()">重試</button>
        </p>
        <template v-else-if="budgets.data.value">
          <p v-if="budgets.data.value.budgets.length === 0" class="muted">尚無預算</p>
          <RouterLink v-for="b in budgets.data.value.budgets" :key="b.budget_id" :to="`/budgets/${b.budget_id}`" class="budget tap">
            <div class="row">
              <span>{{ b.name }}</span>
              <span class="num" :class="{ over: isOver(b.balance) }">{{ isOver(b.balance) ? '超支 ' + formatMoney(b.balance.slice(1), { currency: b.currency }) : '餘額 ' + formatMoney(b.balance, { currency: b.currency }) }}</span>
            </div>
            <div class="sub">本月撥入 {{ formatMoney(b.month_in, { currency: b.currency }) }} · 本月支出 {{ formatMoney(b.month_out, { currency: b.currency }) }}</div>
          </RouterLink>
          <p v-if="budgets.data.value.excluded.draft_count > 0" class="muted">
            另有 {{ budgets.data.value.excluded.draft_count }} 筆草稿未計入
          </p>
        </template>
        <p v-else class="muted">載入中…</p>
      </Card>
    </div>
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; }
.head { display: flex; justify-content: space-between; align-items: center; padding: 0 4px 8px; }
.title { font-size: var(--fs-2xl); font-weight: 700; margin: 0; }
.date { font-size: var(--fs-sm); color: var(--text-muted); }
.stack { display: flex; flex-direction: column; gap: 12px; }
.label { font-size: var(--fs-md); color: var(--text-muted); }
.big { font-size: var(--fs-display); font-weight: 700; font-variant-numeric: tabular-nums; letter-spacing: -0.01em; }
.amounts { display: flex; flex-direction: column; gap: 2px; }
.mid { font-size: var(--fs-2xl); font-weight: 700; font-variant-numeric: tabular-nums; }
.split { display: flex; gap: 16px; font-size: var(--fs-md); color: var(--text-muted); font-variant-numeric: tabular-nums; margin-bottom: 6px; }
.row { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.updates { list-style: none; margin: 0; padding: 0; font-size: var(--fs-sm); color: var(--text-muted); text-align: right; line-height: 1.5; }
.h2 { font-size: var(--fs-body); font-weight: 600; margin: 0 0 8px; }
.row .h2 { margin: 0; }
.link { display: inline-flex; align-items: center; text-decoration: none; background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; margin-bottom: 8px; }
.metric { display: flex; flex-direction: column; gap: 2px; }
.mlabel { font-size: var(--fs-sm); color: var(--text-muted); }
.mval { font-size: var(--fs-lg); font-weight: 700; font-variant-numeric: tabular-nums; }
.rates { width: 100%; border-collapse: collapse; font-size: var(--fs-body-sm); font-variant-numeric: tabular-nums; }
.rates th, .rates td { text-align: right; padding: 4px 0; font-weight: 400; }
.rates th:first-child { text-align: left; }
.rates thead th { font-size: var(--fs-sm); color: var(--text-muted); }
.num { font-variant-numeric: tabular-nums; }
.budget { display: flex; flex-direction: column; gap: 2px; padding: 8px 0; font-size: var(--fs-body-sm); color: inherit; text-decoration: none; }
.sub { font-size: var(--fs-sm); color: var(--text-muted); }
.how { margin-top: 8px; font-size: var(--fs-md); }
.alink { color: inherit; text-decoration: underline; text-decoration-color: var(--border-strong); text-underline-offset: 3px; }
.parts { margin-top: 8px; font-size: var(--fs-md); display: flex; flex-direction: column; gap: 10px; }
.prow { display: flex; justify-content: space-between; gap: 12px; font-variant-numeric: tabular-nums; }
.ptitle { font-weight: 600; border-bottom: 1px solid var(--border); padding-bottom: 2px; }
.pgroup { display: flex; flex-direction: column; gap: 2px; margin-top: 4px; }
.pgname { color: var(--text-muted); }
.pitem { padding-left: 12px; }
.pdate { margin-left: 6px; font-size: var(--fs-sm); color: var(--text-muted); }
.calc { margin-top: 4px; }
.calc td { padding-left: 12px; }
.calc .total th, .calc .total td { font-weight: 700; border-top: 1px solid var(--border); padding-top: 6px; }
.over { color: var(--danger); }
.warn { margin: 6px 0 0; padding: 6px 10px; font-size: var(--fs-md); background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: var(--fs-md); margin: 6px 0 0; }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
small.muted { margin: 0; }
.ranges { display: flex; gap: 6px; margin: 8px 0 4px; flex-wrap: wrap; }
.chip { padding: 0 12px; border: 1px solid var(--border-strong); border-radius: var(--radius-tag); background: var(--bg); color: var(--text); font: inherit; font-size: var(--fs-md); cursor: pointer; }
.chip[aria-pressed="true"] { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
.partial { margin-left: 8px; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
