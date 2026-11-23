<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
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
interface Summary { total_value_twd: string | null; equity_ratio: string | null; bond_ratio: string | null }
interface Trade {
  trade_id: string; event_id: string; date: string; account_name: string
  quantity: string; price: string; fee: string; tax: string; amount: string; note: string
}

const route = useRoute()
const today = todayTaipei()
const instrumentId = computed(() => {
  const p = route.params.instrumentId
  return typeof p === 'string' ? p : ''
})

const holdings = useResource(() => api<Holdings>('GET', `/v1/investments/holdings?as_of=${today}`))
const summary = useResource(() =>
  instrumentId.value ? Promise.resolve(null) : api<Summary>('GET', `/v1/investments/summary?as_of=${today}`),
)
const trades = useResource(() =>
  instrumentId.value
    ? api<{ items: Trade[] }>('GET', `/v1/investments/trades?instrument_id=${encodeURIComponent(instrumentId.value)}`)
    : Promise.resolve(null),
)

const groups = computed(() => {
  const out: { id: string; name: string; items: HoldingItem[] }[] = []
  for (const h of holdings.data.value?.items ?? []) {
    let g = out.find((x) => x.id === h.account_id)
    if (!g) out.push((g = { id: h.account_id, name: h.account_name, items: [] }))
    g.items.push(h)
  }
  return out
})
// 已全數賣出的標的不在持股清單內，找不到時以台幣、無標題處理
const current = computed(() => holdings.data.value?.items.find((h) => h.instrument_id === instrumentId.value) ?? null)
const cur = (c: string | undefined) => (c === 'USD' ? 'USD' : 'TWD')

const ratioText = computed(() => {
  const s = summary.data.value
  if (!s || s.equity_ratio === null || s.bond_ratio === null) return '—'
  return `${formatPercent(s.equity_ratio)} / ${formatPercent(s.bond_ratio)}`
})

const money = (s: string | null, c: string) => (s === null ? '—' : formatMoney(s, { currency: cur(c) }))
const price = (s: string | null, c: string) => (s === null ? '—' : formatPrice(s, { currency: cur(c) }))
// 損益的顏色與正負號：以字串判斷，不經過浮點數
const signClass = (s: string | null) => (s === null ? '' : s.startsWith('-') ? 'neg' : /[1-9]/.test(s) ? 'pos' : '')
const signed = (s: string | null, c: string) => {
  if (s === null) return '—'
  const t = formatMoney(s, { currency: cur(c), sign: true })
  return t
}
const signedRate = (s: string | null) => (s === null ? '—' : s.startsWith('-') || !/[1-9]/.test(s) ? formatPercent(s) : '+' + formatPercent(s))
// 股數：買為 +、賣為 −，保留原字串小數
const qty = (s: string) => (s.startsWith('-') ? '−' + s.slice(1) : '+' + s)
const priceSource = (h: HoldingItem) => (h.price_source === 'manual' ? '手動' : '')
</script>

<template>
  <section class="page">
    <header class="head">
      <RouterLink v-if="instrumentId" to="/investments" class="back tap" aria-label="回投資">‹</RouterLink>
      <h1 class="title">{{ instrumentId ? (current ? `${current.symbol} ${current.name}` : '交易紀錄') : '投資' }}</h1>
    </header>

    <div class="stack">
      <template v-if="!instrumentId">
        <Card>
          <p v-if="summary.error.value" class="err" role="alert">
            載入失敗 <button class="link tap" type="button" @click="summary.reload()">重試</button>
          </p>
          <div v-else-if="summary.data.value" class="grid">
            <div class="metric"><span class="mlabel">總市值</span><span class="mval" data-testid="total">{{ summary.data.value.total_value_twd === null ? '—' : formatMoney(summary.data.value.total_value_twd) }}</span></div>
            <div class="metric"><span class="mlabel">股債比</span><span class="mval" data-testid="ratio">{{ ratioText }}</span></div>
          </div>
          <p v-else class="muted">載入中…</p>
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
      </template>

      <template v-else>
        <p v-if="trades.error.value" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="trades.reload()">重試</button>
        </p>
        <p v-else-if="!trades.data.value" class="muted">載入中…</p>
        <p v-else-if="trades.data.value.items.length === 0" class="muted">尚無交易</p>
        <Card v-for="t in trades.data.value?.items ?? []" :key="t.trade_id">
          <div class="row">
            <strong>{{ formatDate(t.date) }}</strong>
            <span class="num" data-testid="t-amount">{{ formatMoney(t.amount, { currency: cur(current?.currency) }) }}</span>
          </div>
          <div class="sub" data-testid="t-line">
            {{ t.account_name }} · 股數 {{ qty(t.quantity) }} · 成交價 {{ formatPrice(t.price, { currency: cur(current?.currency) }) }}
          </div>
          <div class="sub">
            手續費 {{ formatMoney(t.fee, { currency: cur(current?.currency) }) }} · 交易稅 {{ formatMoney(t.tax, { currency: cur(current?.currency) }) }}
          </div>
          <div v-if="t.note" class="sub" data-testid="t-note">{{ t.note }}</div>
        </Card>
      </template>
    </div>
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; }
.head { display: flex; align-items: center; gap: 8px; padding: 0 4px 8px; }
.title { font-size: 22px; font-weight: 700; margin: 0; flex: 1; }
.back { background: none; border: 0; font-size: 22px; color: var(--accent); text-decoration: none; display: inline-flex; align-items: center; justify-content: center; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.stack { display: flex; flex-direction: column; gap: 12px; }
.h2 { font-size: 15px; font-weight: 600; margin: 0 0 8px; }
.row { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.metric { display: flex; flex-direction: column; gap: 2px; }
.mlabel { font-size: 12px; color: var(--text-muted); }
.mval { font-size: 18px; font-weight: 700; font-variant-numeric: tabular-nums; }
.hold { display: flex; flex-direction: column; gap: 2px; padding: 8px 0; font-size: 14px; color: inherit; text-decoration: none; }
.muted-inline { font-weight: 400; font-size: 12px; color: var(--text-muted); }
.sub { font-size: 12px; color: var(--text-muted); font-variant-numeric: tabular-nums; }
.num { font-variant-numeric: tabular-nums; }
.pos { color: #15803d; }
.neg { color: var(--danger); }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: 13px; font-weight: 600; cursor: pointer; padding: 0; }
.err { color: var(--danger); font-size: 13px; margin: 6px 0 0; }
.muted { margin: 6px 0 0; font-size: 12px; color: var(--text-muted); }
</style>
