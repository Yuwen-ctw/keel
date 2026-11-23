<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../lib/api'
import { useResource } from '../lib/useResource'
import { todayTaipei, formatDate } from '../lib/dates'
import { formatMoney, formatPercent } from '../lib/money'
import Card from '../components/Card.vue'
import Sparkline from '../components/Sparkline.vue'

interface AssetLine { account_id: string; name: string; as_of_date: string }
interface NetWorth {
  total_assets: string; total_liabilities: string; net_worth: string
  incomplete: boolean; missing: string[]; excluded: { draft_count: number }
  source?: 'computed' | 'snapshot'
}
interface Series {
  points: { date: string; net_worth: string; incomplete: boolean; source: 'computed' | 'snapshot' }[]
  snapshot_boundary: string
  excluded: { draft_count: number }
}
interface Unallocated { cash_twd: string; credit_card_twd: string; budget_total: string; amount: string; accounts: AssetLine[]; incomplete: boolean; excluded: { draft_count: number } }
interface Holding { instrument_id: string; symbol: string; quantity: string; price: string | null; price_date: string; market_value: string | null }
interface Basket {
  account_id: string; name: string; currency: string; holdings: Holding[]
  total_value: string | null; return_rate: string | null; xirr: string | null
}
interface Summary {
  baskets: Basket[]; total_value_twd: string | null; equity_ratio: string | null; bond_ratio: string | null
  incomplete: boolean; missing_prices: string[]; missing_fx: boolean; excluded: { draft_count: number }
}
interface Budgets { budgets: { budget_id: string; name: string; balance: string; month_in: string; month_out: string }[]; excluded: { draft_count: number } }

const today = todayTaipei()
// 一年前：只動年份字串；2/29 退成 2/28，避免時區與溢位問題
function yearAgo(d: string): string {
  const y = Number(d.slice(0, 4)) - 1
  const md = d.slice(5)
  return `${y}-${md === '02-29' ? '02-28' : md}`
}
const from = yearAgo(today)

const netWorth = useResource(() => api<NetWorth>('GET', `/v1/reports/net-worth?as_of=${today}`))
const series = useResource(() => api<Series>('GET', `/v1/reports/net-worth/series?from=${from}&to=${today}`))
const unallocated = useResource(() => api<Unallocated>('GET', `/v1/reports/unallocated?as_of=${today}`))
const summary = useResource(() => api<Summary>('GET', `/v1/investments/summary?as_of=${today}`))
const budgets = useResource(() => api<Budgets>('GET', `/v1/reports/budgets?as_of=${today}&month=${today.slice(0, 7)}`))

const sparkPoints = computed(() =>
  (series.data.value?.points ?? []).filter((p) => !p.incomplete).map((p) => ({ date: p.date, value: p.net_worth })),
)
// 分界日必須落在（已過濾後的）走勢範圍內才標記
const boundary = computed(() => {
  const b = series.data.value?.snapshot_boundary ?? ''
  const pts = sparkPoints.value
  if (!b || pts.length < 2 || b < pts[0].date || b > pts[pts.length - 1].date) return ''
  return b
})

function missingText(items: string[], fx = false): string {
  const names = items.map((s) => (s === 'USDTWD' ? '美元匯率' : s))
  if (fx && !names.includes('美元匯率')) names.push('美元匯率')
  return `資料不完整：缺 ${names.join('、')}`
}
const nwMissing = computed(() => {
  const d = netWorth.data.value
  if (!d?.incomplete) return ''
  if (d.source === 'snapshot' && d.missing.length === 0) return '資料不完整：使用較早的月底快照'
  return missingText(d.missing)
})
const invMissing = computed(() => {
  const d = summary.data.value
  return d?.incomplete ? missingText(d.missing_prices, d.missing_fx) : ''
})
const nwDrafts = computed(
  () => netWorth.data.value?.excluded.draft_count || series.data.value?.excluded.draft_count || 0,
)

const isOver = (s: string) => s.startsWith('-')

const showDetail = ref(false)
const showHow = ref(false)
const money = (s: string | null) => (s === null ? '—' : formatMoney(s))
const cur = (c: string) => (c === 'USD' ? 'USD' : 'TWD')
const ratioText = computed(() => {
  const s = summary.data.value
  if (!s || s.equity_ratio === null || s.bond_ratio === null) return '—'
  return `${formatPercent(s.equity_ratio)} / ${formatPercent(s.bond_ratio)}`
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
        <template v-else-if="netWorth.data.value">
          <div class="big" data-testid="nw-headline">{{ formatMoney(netWorth.data.value.net_worth) }}</div>
          <div class="split">
            <span>資產 {{ formatMoney(netWorth.data.value.total_assets) }}</span>
            <span>負債 {{ formatMoney(netWorth.data.value.total_liabilities) }}</span>
          </div>
          <p v-if="nwMissing" class="warn">{{ nwMissing }}<span class="partial">不含缺漏項目</span></p>
        </template>
        <p v-else class="muted">載入中…</p>
        <p v-if="series.error.value" class="err" role="alert" data-testid="series-error">
          走勢載入失敗 <button class="link tap" type="button" @click="series.reload()">重試</button>
        </p>
        <Sparkline v-else :points="sparkPoints" :boundary="boundary" />
        <p v-if="boundary" class="muted" data-testid="nw-boundary">
          {{ formatDate(boundary) }} 此前為 Excel 月底數字（虛線）
        </p>
        <p v-if="nwDrafts > 0" class="muted">另有 {{ nwDrafts }} 筆草稿未計入</p>
      </Card>

      <Card>
        <div class="row">
          <div class="label">未分配的錢</div>
          <button class="link tap" type="button" :aria-expanded="showHow" @click="showHow = !showHow">怎麼算</button>
        </div>
        <p v-if="unallocated.error.value" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="unallocated.reload()">重試</button>
        </p>
        <template v-else-if="unallocated.data.value">
          <div class="row">
            <div class="mid" data-testid="un-amount">{{ formatMoney(unallocated.data.value.amount) }}</div>
            <ul class="updates">
              <li v-for="a in unallocated.data.value.accounts" :key="a.account_id">
                {{ a.name }}{{ a.as_of_date ? `更新 ${formatDate(a.as_of_date)}` : '尚未更新' }}
              </li>
            </ul>
          </div>
          <div v-if="showHow" class="how" data-testid="un-how">
            <p class="formula">
              現金帳戶合計 {{ formatMoney(unallocated.data.value.cash_twd) }}
              − 信用卡未繳 {{ formatMoney(unallocated.data.value.credit_card_twd) }}
              − 預算餘額合計 {{ formatMoney(unallocated.data.value.budget_total) }}
              = 未分配 {{ formatMoney(unallocated.data.value.amount) }}
            </p>
            <p class="muted">未分配代表還沒被分到任何預算的錢。</p>
          </div>
          <p v-if="unallocated.data.value.incomplete" class="warn">資料不完整<span class="partial">不含缺漏項目</span></p>
          <p v-if="unallocated.data.value.excluded.draft_count > 0" class="muted">
            另有 {{ unallocated.data.value.excluded.draft_count }} 筆草稿未計入
          </p>
        </template>
        <p v-else class="muted">載入中…</p>
      </Card>

      <Card>
        <div class="row">
          <h2 class="h2">投資</h2>
          <button class="link tap" type="button" :aria-expanded="showDetail" @click="showDetail = !showDetail">明細</button>
        </div>
        <p v-if="summary.error.value" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="summary.reload()">重試</button>
        </p>
        <template v-else-if="summary.data.value">
          <div class="grid">
            <div class="metric"><span class="mlabel">總市值</span><span class="mval">{{ money(summary.data.value.total_value_twd) }}</span></div>
            <div class="metric"><span class="mlabel">股債比</span><span class="mval">{{ ratioText }}</span></div>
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

          <div v-if="showDetail" class="detail">
            <div v-for="b in summary.data.value.baskets" :key="b.account_id" class="basket">
              <div class="row">
                <strong>{{ b.name }}</strong>
                <span class="num">{{ b.total_value === null ? '缺價格' : formatMoney(b.total_value, { currency: cur(b.currency) }) }}</span>
              </div>
              <ul class="holdings">
                <li v-for="h in b.holdings" :key="h.instrument_id" class="row">
                  <span>{{ h.symbol }} × {{ h.quantity }}</span>
                  <span class="num">
                    {{ h.market_value === null ? '缺價格' : formatMoney(h.market_value, { currency: cur(b.currency) }) }}
                    <small v-if="h.price_date" class="muted">（價格日 {{ formatDate(h.price_date) }}）</small>
                  </span>
                </li>
              </ul>
            </div>
          </div>
        </template>
        <p v-else class="muted">載入中…</p>
      </Card>

      <Card>
        <h2 class="h2">預算剩餘</h2>
        <p v-if="budgets.error.value" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="budgets.reload()">重試</button>
        </p>
        <template v-else-if="budgets.data.value">
          <p v-if="budgets.data.value.budgets.length === 0" class="muted">尚無預算</p>
          <RouterLink v-for="b in budgets.data.value.budgets" :key="b.budget_id" :to="`/budgets/${b.budget_id}`" class="budget tap">
            <div class="row">
              <span>{{ b.name }}</span>
              <span class="num" :class="{ over: isOver(b.balance) }">{{ isOver(b.balance) ? '超支 ' + formatMoney(b.balance.slice(1)) : '剩 ' + formatMoney(b.balance) }}</span>
            </div>
            <div class="sub">本月 撥入 {{ formatMoney(b.month_in) }} · 花費 {{ formatMoney(b.month_out) }}</div>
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
.title { font-size: 22px; font-weight: 700; margin: 0; }
.date { font-size: 12px; color: var(--text-muted); }
.stack { display: flex; flex-direction: column; gap: 12px; }
.label { font-size: 13px; color: var(--text-muted); }
.big { font-size: 34px; font-weight: 700; font-variant-numeric: tabular-nums; letter-spacing: -0.01em; }
.mid { font-size: 22px; font-weight: 700; font-variant-numeric: tabular-nums; }
.split { display: flex; gap: 16px; font-size: 13px; color: var(--text-muted); font-variant-numeric: tabular-nums; margin-bottom: 6px; }
.row { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.updates { list-style: none; margin: 0; padding: 0; font-size: 12px; color: var(--text-muted); text-align: right; line-height: 1.5; }
.h2 { font-size: 15px; font-weight: 600; margin: 0 0 8px; }
.row .h2 { margin: 0; }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: 13px; font-weight: 600; cursor: pointer; padding: 0; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; margin-bottom: 8px; }
.metric { display: flex; flex-direction: column; gap: 2px; }
.mlabel { font-size: 12px; color: var(--text-muted); }
.mval { font-size: 18px; font-weight: 700; font-variant-numeric: tabular-nums; }
.rates { width: 100%; border-collapse: collapse; font-size: 14px; font-variant-numeric: tabular-nums; }
.rates th, .rates td { text-align: right; padding: 4px 0; font-weight: 400; }
.rates th:first-child { text-align: left; }
.rates thead th { font-size: 12px; color: var(--text-muted); }
.detail { margin-top: 12px; border-top: 1px solid var(--border); padding-top: 8px; display: flex; flex-direction: column; gap: 10px; }
.holdings { list-style: none; margin: 4px 0 0; padding: 0 0 0 8px; font-size: 13px; display: flex; flex-direction: column; gap: 2px; }
.num { font-variant-numeric: tabular-nums; }
.budget { display: flex; flex-direction: column; gap: 2px; padding: 8px 0; font-size: 14px; color: inherit; text-decoration: none; }
.sub { font-size: 12px; color: var(--text-muted); }
.how { margin-top: 8px; font-size: 13px; }
.formula { margin: 0; font-variant-numeric: tabular-nums; }
.over { color: var(--danger); }
.warn { margin: 6px 0 0; padding: 6px 10px; font-size: 13px; background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: 13px; margin: 6px 0 0; }
.muted { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); }
small.muted { margin: 0; }
.partial { margin-left: 8px; font-size: 12px; color: var(--text-muted); }
</style>
