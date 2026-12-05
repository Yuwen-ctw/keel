<script setup lang="ts">
import Icon from '../components/Icon.vue'
import { computed, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { goBackOr } from '../lib/overviewNav'
import { api } from '../lib/api'
import { useResource } from '../lib/useResource'
import { useCachedResource } from '../lib/useCachedResource'
import { formatDate, formatDateY, todayTaipei } from '../lib/dates'
import { formatMoney, formatPrice } from '../lib/money'
import { amountClass, formatQuantity, rateClass, signedAmount, signedRate } from '../lib/returns'
import Card from '../components/Card.vue'
import Button from '../components/Button.vue'
import FormField from '../components/FormField.vue'
import Sheet from '../components/Sheet.vue'
import { useFormErrors } from '../lib/formErrors'

interface Instrument { id: string; symbol: string; name: string; currency: string; asset_class: string }
interface Trade {
  trade_id: string; event_id: string; date: string; account_name: string
  quantity: string; price: string; fee: string; tax: string; amount: string; note: string
}
interface HoldingItem {
  account_id: string; account_name: string; instrument_id: string
  quantity: string; avg_cost: string | null
  price: string | null; price_date: string; price_source: string
  market_value: string | null; unrealized: string | null; return_rate: string | null
}
interface SummaryHolding {
  kind: 'holding'; instrument_id: string
  quantity: string; avg_cost?: string; market_value: string | null; unrealized: string | null; return_rate: string | null
}
interface SummaryCash { kind: 'cash'; market_value: string | null }
type SummaryItem = SummaryHolding | SummaryCash
interface Summary { baskets: { account_id: string }[]; markets: { items: SummaryItem[]; closed: { instrument_id: string }[] }[] }

const route = useRoute()
const router = useRouter()
const id = computed(() => String(route.params.instrumentId ?? ''))
const today = todayTaipei()

const instrument = useResource(() => api<Instrument>('GET', `/v1/instruments/${encodeURIComponent(id.value)}`))
const trades = useResource(() =>
  api<{ items: Trade[] }>('GET', `/v1/investments/trades?instrument_id=${encodeURIComponent(id.value)}`),
)
const holdings = useResource(() => api<{ items: HoldingItem[] }>('GET', `/v1/investments/holdings?as_of=${today}`))
const summary = useCachedResource<Summary>(() => `/v1/investments/summary?as_of=${today}`)

// 不存在（404）或 ID 格式錯誤（400）都視為找不到
const notFound = computed(() => {
  const e = instrument.error.value
  return !!e && (e.status === 404 || e.status === 400)
})
const failed = computed(
  () => (instrument.error.value && !notFound.value) || trades.error.value || holdings.error.value || summary.error.value,
)
function retry() {
  void instrument.reload()
  void trades.reload()
  void holdings.reload()
  void summary.reload()
}

const cur = computed(() => (instrument.data.value?.currency === 'USD' ? 'USD' : 'TWD'))
const money = (s: string | null) => (s === null ? '—' : formatMoney(s, { currency: cur.value }))
const abs = (s: string) => (s.startsWith('-') ? s.slice(1) : s)
// 股數：買為 +、賣為 −
const qty = (s: string) => (s.startsWith('-') ? '−' + s.slice(1) : '+' + s)
// 種類：備註以「持股校正」開頭為校正，股數為負為賣出，其餘為買進
const tradeKind = (t: Trade) =>
  t.note.startsWith('持股校正') ? { text: '校正', cls: 'adjust' } : t.quantity.startsWith('-') ? { text: '賣出', cls: 'sell' } : { text: '買進', cls: 'buy' }

// 持股：合計取自 summary（後端已合併各帳戶），價格與各帳戶取自 holdings
const holdingRow = computed<SummaryHolding | null>(() => {
  for (const m of summary.data.value?.markets ?? []) {
    for (const x of m.items) if (x.kind === 'holding' && x.instrument_id === id.value) return x
  }
  return null
})
const isClosed = computed(() => (summary.data.value?.markets ?? []).some((m) => m.closed.some((c) => c.instrument_id === id.value)))
const mine = computed(() => (holdings.data.value?.items ?? []).filter((h) => h.instrument_id === id.value))
const priced = computed(() => mine.value.find((h) => h.price !== null) ?? mine.value[0] ?? null)
// 各帳戶只列 summary 的籃子（啟用中的證券帳戶），與合計的範圍一致；holdings 含已封存帳戶
const basketIds = computed(() => new Set((summary.data.value?.baskets ?? []).map((b) => b.account_id)))
const accounts = computed(() => mine.value.filter((h) => basketIds.value.has(h.account_id) && isPositive(h.quantity)))
// 股數大於 0：不以負號開頭且不是全 0（賣超帳戶為負）
const isPositive = (q: string) => !q.trim().startsWith('-') && /[1-9]/.test(q)
const SOURCE_LABEL: Record<string, string> = { manual: '手動', twse: '證交所', tpex: '櫃買中心', yahoo: 'Yahoo' }
const priceSource = (h: HoldingItem) => SOURCE_LABEL[h.price_source] ?? h.price_source
const detail = (quantity: string, avg: string | null | undefined) =>
  `${formatQuantity(quantity)} 股 · ${avg ? formatPrice(avg, { currency: cur.value }) : '—'}`

// 編輯名稱與股債類別；代號、市場、幣別建立後不能修改
const showEdit = ref(false)
const edit = reactive({ name: '', asset_class: 'equity' })
const editForm = useFormErrors(['name', 'asset_class'])
function openEdit() {
  const i = instrument.data.value
  if (!i) return
  edit.name = i.name
  edit.asset_class = i.asset_class === 'bond' ? 'bond' : 'equity'
  editForm.clear()
  showEdit.value = true
}
async function submitEdit() {
  const ok = await editForm.run(() =>
    api('PATCH', `/v1/instruments/${encodeURIComponent(id.value)}`, { name: edit.name, asset_class: edit.asset_class }),
  )
  if (ok) {
    showEdit.value = false
    await instrument.reload()
  }
}
</script>

<template>
  <section class="page">
    <header class="head">
      <button type="button" class="back tap" aria-label="回投資組合" @click="goBackOr(router, '/overview?tab=inv')"><Icon name="back" /></button>
      <div class="titles">
        <h1 class="title">{{ instrument.data.value ? instrument.data.value.symbol : '交易紀錄' }}</h1>
        <div v-if="instrument.data.value" class="full-name" data-testid="full-name">{{ instrument.data.value.name }}</div>
      </div>
      <button
        v-if="instrument.data.value"
        type="button"
        class="link tap"
        data-testid="edit-instrument"
        @click="openEdit"
      >編輯</button>
    </header>

    <div class="stack">
      <p v-if="notFound" class="err" role="alert" data-testid="not-found">找不到這個標的</p>
      <p v-else-if="failed" class="err" role="alert">
        載入失敗 <button class="link tap" type="button" @click="retry">重試</button>
      </p>
      <p v-else-if="!trades.data.value || !instrument.data.value || !holdings.data.value || !summary.data.value" class="muted">載入中…</p>
      <template v-else>
        <Card v-if="isClosed" data-testid="holding-card">
          <div class="closed">已出清</div>
        </Card>
        <Card v-else-if="holdingRow" data-testid="holding-card">
          <div class="label">市值</div>
          <div class="line big">
            <span class="num value" data-testid="h-value">{{ money(holdingRow.market_value) }}</span>
            <span class="pill" :class="rateClass(holdingRow.return_rate)" data-testid="h-pill">{{ signedRate(holdingRow.return_rate) }}</span>
          </div>
          <div class="num pnl" :class="amountClass(holdingRow.unrealized, cur)" data-testid="h-pnl">{{ signedAmount(holdingRow.unrealized, cur) }}</div>
          <div class="kv kv-first" data-testid="kv-first">
            <span class="label">股數 · 均價</span>
            <span class="num" data-testid="h-detail">{{ detail(holdingRow.quantity, holdingRow.avg_cost) }}</span>
          </div>
          <div class="kv">
            <span class="label">現價</span>
            <span class="right">
              <span class="num" data-testid="h-price">{{ priced?.price ? formatPrice(priced.price, { currency: cur }) : '—' }}</span>
              <span v-if="priced?.price" class="sub num" data-testid="h-price-src">{{ formatDate(priced.price_date) }}{{ priceSource(priced) ? ' ' + priceSource(priced) : '' }}</span>
            </span>
          </div>
        </Card>

        <Card v-if="!isClosed && accounts.length >= 2" data-testid="accounts">
          <h2 class="h2">各帳戶</h2>
          <div v-for="h in accounts" :key="h.account_id" class="acct indent" data-testid="account-row">
            <div class="line">
              <span class="who">
                <strong data-testid="a-name">{{ h.account_name }}</strong>
                <span class="pill" :class="rateClass(h.return_rate)" data-testid="a-pill">{{ signedRate(h.return_rate) }}</span>
              </span>
              <span class="num" data-testid="a-value">{{ money(h.market_value) }}</span>
            </div>
            <div class="line sub">
              <span class="num" data-testid="a-detail">{{ detail(h.quantity, h.avg_cost) }}</span>
              <span class="num pnl" :class="amountClass(h.unrealized, cur)" data-testid="a-pnl">{{ signedAmount(h.unrealized, cur) }}</span>
            </div>
          </div>
        </Card>

        <p v-if="trades.data.value.items.length === 0" class="muted">尚無交易</p>
        <Card v-else data-testid="trades-card">
          <h2 class="h2">交易紀錄</h2>
          <div v-for="t in trades.data.value.items" :key="t.trade_id" class="trade indent" data-testid="trade-row">
            <div class="line">
              <span class="who">
                <strong>{{ formatDateY(t.date) }}</strong>
                <span class="kind" :class="tradeKind(t).cls" data-testid="t-kind">{{ tradeKind(t).text }}</span>
              </span>
              <span class="num" data-testid="t-amount">{{ money(abs(t.amount)) }}</span>
            </div>
            <div class="sub" data-testid="t-line">
              {{ t.account_name }} · {{ qty(t.quantity) }} 股 · 成交價 {{ formatPrice(t.price, { currency: cur }) }}
            </div>
            <div class="sub">手續費 {{ money(t.fee) }} · 交易稅 {{ money(t.tax) }}</div>
            <div v-if="t.note" class="sub" data-testid="t-note">{{ t.note }}</div>
          </div>
        </Card>
      </template>
    </div>

    <Sheet v-model="showEdit" title="編輯標的">
      <form class="st-form" novalidate data-testid="instrument-form" @submit.prevent="submitEdit">
        <p v-if="editForm.general.value" class="st-err" role="alert">{{ editForm.general.value }}</p>
        <FormField label="名稱" :error="editForm.errors.name">
          <input v-model="edit.name" type="text" maxlength="50" data-testid="instrument-name" />
        </FormField>
        <FormField label="股債類別" :error="editForm.errors.asset_class">
          <select v-model="edit.asset_class" data-testid="instrument-class">
            <option value="equity">股票</option>
            <option value="bond">債券</option>
          </select>
        </FormField>
        <p class="st-muted">代號、市場與幣別建立後不能修改。</p>
        <Button type="submit" variant="primary" block :disabled="editForm.busy.value">儲存</Button>
      </form>
    </Sheet>
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; }
.head { display: flex; align-items: center; gap: 8px; padding: 0 4px 8px; }
.titles { flex: 1; min-width: 0; }
.title { font-size: var(--fs-2xl); font-weight: 700; margin: 0; }
.full-name { font-size: var(--fs-sm); color: var(--text-muted); }
.back { background: none; border: 0; font-size: var(--fs-2xl); color: var(--accent); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.stack { display: flex; flex-direction: column; gap: 12px; }
.line { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.who { display: flex; align-items: center; gap: 8px; min-width: 0; }
.label { font-size: var(--fs-sm); color: var(--text-muted); }
.big { justify-content: flex-start; }
.value { font-size: var(--fs-xl); font-weight: 700; }
.kv { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; padding: 8px 0 0; }
.kv-first { margin-top: 10px; border-top: 1px solid var(--border); }
.right { display: flex; flex-direction: column; align-items: flex-end; }
.closed { font-size: var(--fs-body); font-weight: 600; color: var(--text-muted); }
.h2 { font-size: var(--fs-body); font-weight: 600; margin: 0 0 6px; padding-bottom: 6px; border-bottom: 1px solid var(--border); }
.indent { padding-left: 12px; }
.acct, .trade { display: flex; flex-direction: column; gap: 2px; padding-top: 8px; padding-bottom: 8px; }
.acct + .acct, .trade + .trade { border-top: 1px solid var(--border); }
.sub { font-size: var(--fs-sm); color: var(--text-muted); font-variant-numeric: tabular-nums; }
.num { font-variant-numeric: tabular-nums; }
.pill { padding: 0 8px; border-radius: var(--radius-tag); font-size: var(--fs-xs); font-variant-numeric: tabular-nums; background: var(--bg-subtle); color: var(--text-muted); }
.pill.pos { background: var(--accent-soft); color: var(--accent); }
.pill.neg { background: var(--danger-soft); color: var(--danger); }
.pnl.pos { color: var(--accent); }
.pnl.neg { color: var(--danger); }
.kind { padding: 0 8px; border-radius: var(--radius-tag); font-size: var(--fs-xs); background: var(--bg-subtle); color: var(--text-muted); }
.kind.adjust { background: var(--bg-subtle); color: var(--text-muted); }
.kind.buy { background: var(--accent-soft); color: var(--accent); }
.kind.sell { background: var(--danger-soft); color: var(--danger); }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.err { color: var(--danger); font-size: var(--fs-md); margin: 6px 0 0; }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
