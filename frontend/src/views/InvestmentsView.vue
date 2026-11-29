<script setup lang="ts">
import Icon from '../components/Icon.vue'
import { computed } from 'vue'
import { api } from '../lib/api'
import { useResource } from '../lib/useResource'
import { todayTaipei, formatDate } from '../lib/dates'
import { formatMoney, formatPercent, formatPrice } from '../lib/money'
import Card from '../components/Card.vue'

interface HoldingItem {
  account_id: string; account_name: string; instrument_id: string
  symbol: string; name: string; market: string; currency: string
  quantity: string; avg_cost: string | null; cost: string
  price: string | null; price_date: string; price_source: string
  market_value: string | null; unrealized: string | null; return_rate: string | null
}
interface Holdings { as_of: string; items: HoldingItem[] }
interface Summary {
  total_value_twd: string | null; equity_ratio: string | null; bond_ratio: string | null
  incomplete: boolean; missing_prices: string[]; missing_fx: boolean
}

const today = todayTaipei()
const holdings = useResource(() => api<Holdings>('GET', `/v1/investments/holdings?as_of=${today}&include_closed=1`))
const summary = useResource(() => api<Summary>('GET', `/v1/investments/summary?as_of=${today}`))

// 股數為 0 的已出清標的另列一區；同一標的可能出現在多個帳戶，只列一次；其他帳戶仍持有的不列
const closed = computed(() => {
  const items = holdings.data.value?.items ?? []
  const seen = new Set(items.filter((h) => !isClosed(h)).map((h) => h.instrument_id)) // 其他帳戶仍持有的不算出清
  return items.filter((h) => isClosed(h) && !seen.has(h.instrument_id) && seen.add(h.instrument_id))
})
const isClosed = (h: HoldingItem) => !/[1-9]/.test(h.quantity)

const groups = computed(() => {
  const out: { id: string; name: string; items: HoldingItem[] }[] = []
  for (const h of holdings.data.value?.items ?? []) {
    if (isClosed(h)) continue
    let g = out.find((x) => x.id === h.account_id)
    if (!g) out.push((g = { id: h.account_id, name: h.account_name, items: [] }))
    g.items.push(h)
  }
  return out
})
const cur = (c: string) => (c === 'USD' ? 'USD' : 'TWD')

const ratioText = computed(() => {
  const s = summary.data.value
  if (!s || s.equity_ratio === null || s.bond_ratio === null) return '—'
  return `${formatPercent(s.equity_ratio)} / ${formatPercent(s.bond_ratio)}`
})

const money = (s: string | null, c: string) => (s === null ? '—' : formatMoney(s, { currency: cur(c) }))
const price = (s: string | null, c: string) => (s === null ? '—' : formatPrice(s, { currency: cur(c) }))
// 損益的顏色與正負號：以字串判斷，不經過浮點數
const signClass = (s: string | null) => (s === null ? '' : s.startsWith('-') ? 'neg' : /[1-9]/.test(s) ? 'pos' : '')
const signed = (s: string | null, c: string) => (s === null ? '—' : formatMoney(s, { currency: cur(c), sign: true }))
const signedRate = (s: string | null) => (s === null ? '—' : s.startsWith('-') || !/[1-9]/.test(s) ? formatPercent(s) : '+' + formatPercent(s))
function missingText(items: string[], fx: boolean): string {
  const names = items.map((x) => (x === 'USDTWD' ? '美元匯率' : x))
  if (fx && !names.includes('美元匯率')) names.push('美元匯率')
  return `資料不完整：缺 ${names.join('、')}`
}
const invMissing = computed(() => {
  const d = summary.data.value
  return d?.incomplete ? missingText(d.missing_prices, d.missing_fx) : ''
})
const SOURCE_LABEL: Record<string, string> = { manual: '手動', twse: '證交所', tpex: '櫃買中心', yahoo: 'Yahoo' }
const priceSource = (h: HoldingItem) => SOURCE_LABEL[h.price_source] ?? h.price_source
</script>

<template>
  <section class="page">
    <header class="head">
      <RouterLink to="/overview" class="back tap" aria-label="回總覽"><Icon name="back" /></RouterLink>
      <h1 class="title">投資</h1>
    </header>

    <div class="stack">
      <Card>
          <p v-if="summary.error.value" class="err" role="alert">
            載入失敗 <button class="link tap" type="button" @click="summary.reload()">重試</button>
          </p>
          <div v-else-if="summary.data.value" class="grid">
            <div class="metric"><span class="mlabel">總市值</span><span class="mval" data-testid="total">{{ summary.data.value.total_value_twd === null ? '—' : formatMoney(summary.data.value.total_value_twd) }}</span></div>
            <div class="metric"><span class="mlabel">股債比</span><span class="mval" data-testid="ratio">{{ ratioText }}</span></div>
          </div>
          <p v-else class="muted">載入中…</p>
          <p v-if="invMissing" class="warn" data-testid="inv-missing">{{ invMissing }}</p>
        </Card>

        <p v-if="holdings.error.value" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="holdings.reload()">重試</button>
        </p>
        <p v-else-if="!holdings.data.value" class="muted">載入中…</p>
        <p v-else-if="groups.length === 0" class="muted">目前沒有持股</p>
        <Card v-for="g in groups" :key="g.id">
          <h2 class="h2">{{ g.name }}</h2>
          <RouterLink v-for="h in g.items" :key="h.instrument_id" :to="`/investments/${h.instrument_id}`" class="hold" data-testid="holding">
            <div class="row">
              <strong>{{ h.symbol }} <span class="muted-inline">{{ h.name }}</span></strong>
              <span class="num">{{ money(h.market_value, h.currency) }}</span>
            </div>
            <div class="sub">
              股數 {{ h.quantity }} · 均價 {{ h.avg_cost === null ? '—' : price(h.avg_cost, h.currency) }}
            </div>
            <div class="sub">
              現價 {{ price(h.price, h.currency) }}
              <template v-if="h.price !== null">
                （{{ formatDate(h.price_date) }}<template v-if="priceSource(h)"> {{ priceSource(h) }}</template>）
              </template>
            </div>
            <div class="sub">
              未實現
              <span data-testid="pl" :class="signClass(h.unrealized)">{{ signed(h.unrealized, h.currency) }}</span>
              <span data-testid="rr" :class="signClass(h.return_rate)"> {{ signedRate(h.return_rate) }}</span>
            </div>
          </RouterLink>
        </Card>

        <Card v-if="closed.length">
          <h2 class="h2">已出清</h2>
          <RouterLink v-for="h in closed" :key="h.instrument_id" :to="`/investments/${h.instrument_id}`" class="hold" data-testid="closed-holding">
            <strong>{{ h.symbol }} <span class="muted-inline">{{ h.name }}</span></strong>
          </RouterLink>
        </Card>
    </div>
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; }
.head { display: flex; align-items: center; gap: 8px; padding: 0 4px 8px; }
.title { font-size: var(--fs-2xl); font-weight: 700; margin: 0; flex: 1; }
.back { background: none; border: 0; font-size: var(--fs-2xl); color: var(--accent); text-decoration: none; display: inline-flex; align-items: center; justify-content: center; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.stack { display: flex; flex-direction: column; gap: 12px; }
.h2 { font-size: var(--fs-body); font-weight: 600; margin: 0 0 8px; }
.row { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.metric { display: flex; flex-direction: column; gap: 2px; }
.mlabel { font-size: var(--fs-sm); color: var(--text-muted); }
.mval { font-size: var(--fs-lg); font-weight: 700; font-variant-numeric: tabular-nums; }
.hold { display: flex; flex-direction: column; gap: 2px; padding: 8px 0; font-size: var(--fs-body-sm); color: inherit; text-decoration: none; }
.muted-inline { font-weight: 400; font-size: var(--fs-sm); color: var(--text-muted); }
.sub { font-size: var(--fs-sm); color: var(--text-muted); font-variant-numeric: tabular-nums; }
.num { font-variant-numeric: tabular-nums; }
.pos { color: var(--accent); }
.neg { color: var(--danger); }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.err { color: var(--danger); font-size: var(--fs-md); margin: 6px 0 0; }
.warn { margin: 6px 0 0; padding: 6px 10px; font-size: var(--fs-md); background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
