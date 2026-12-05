<script lang="ts">
// 已出清的展開狀態（依市場）：放模組層級，同一次瀏覽內換頁回來仍保持；重新整理才清空
import { reactive } from 'vue'
const closedOpen = reactive<Record<string, boolean>>({})
</script>

<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { useCachedResource } from '../../lib/useCachedResource'
import { todayTaipei } from '../../lib/dates'
import { formatMoney, formatPercent, formatPrice, type Currency } from '../../lib/money'
import { amountClass, formatQuantity, rateClass, signedAmount, signedRate } from '../../lib/returns'
import { onFirstData } from '../../lib/overviewNav'
import Card from '../Card.vue'
import Icon from '../Icon.vue'

interface MarketItem {
  kind: 'holding' | 'cash'; instrument_id?: string; account_id?: string; symbol?: string; name?: string
  quantity?: string; avg_cost?: string; market_value: string | null; unrealized?: string | null; return_rate?: string | null
}
interface Market {
  market: 'TW' | 'US'; currency: Currency; total_value: string | null; total_value_twd: string | null
  return_rate: string | null; xirr: string | null; items: MarketItem[]; closed: { instrument_id: string; symbol: string }[]
}
interface Summary {
  markets: Market[]; total_value_twd: string | null; equity_ratio: string | null
  incomplete: boolean; missing_prices: string[]; missing_fx: boolean; excluded: { draft_count: number }
}

// 分頁開啟時才查詢投資摘要
const today = todayTaipei()
const summary = useCachedResource<Summary>(() => `/v1/investments/summary?as_of=${today}`)
const emit = defineEmits<{ ready: [] }>()
onFirstData(() => summary.data.value, () => emit('ready'))

const MARKET_NAMES = { TW: '台股', US: '美股' } as const
const money = (v: string | null, currency: Currency = 'TWD') => (v === null ? '—' : formatMoney(v, { currency }))
// 股數 · 均價；賣超（沒有均價）只顯示股數
const detail = (it: MarketItem, currency: Currency) =>
  `${formatQuantity(it.quantity ?? '0')} 股` + (it.avg_cost ? ` · 均價 ${formatPrice(it.avg_cost, { currency })}` : '')

const equityText = computed(() => formatPercent(summary.data.value?.equity_ratio ?? null))
const missing = computed(() => {
  const d = summary.data.value
  if (!d?.incomplete) return ''
  const names = d.missing_prices.map((s) => (s === 'USDTWD' ? '美元匯率' : s))
  if (d.missing_fx && !names.includes('美元匯率')) names.push('美元匯率')
  return `資料不完整：缺 ${names.join('、')}`
})
</script>

<template>
  <div class="stack">
    <Card data-testid="summary">
      <div class="head">
        <span class="title">投資組合</span>
      </div>
      <p v-if="summary.error.value" class="err" role="alert">
        載入失敗 <button class="link tap" type="button" @click="summary.reload()">重試</button>
      </p>
      <template v-else-if="summary.data.value">
        <div class="totals">
          <div><div class="label">總市值</div><div class="total num">{{ money(summary.data.value.total_value_twd) }}</div></div>
          <div><div class="label">股票比重</div><div class="total num" data-testid="equity-ratio">{{ equityText }}</div></div>
        </div>
        <p v-if="missing" class="warn">{{ missing }}</p>
        <p v-if="summary.data.value.excluded.draft_count > 0" class="muted">
          另有 {{ summary.data.value.excluded.draft_count }} 筆草稿未計入
        </p>
      </template>
      <p v-else class="muted">載入中…</p>
    </Card>

    <Card v-if="summary.data.value && summary.data.value.markets.length > 0" data-testid="market">
      <div v-for="m in summary.data.value.markets" :key="m.market" class="group" data-testid="market-group">
        <div class="gtitle">
          <span data-testid="market-title">{{ MARKET_NAMES[m.market] }}</span>
          <span class="num" data-testid="market-total">{{ money(m.total_value, m.currency) }}</span>
        </div>
        <div class="sub num rates line" data-testid="market-rates">
          <span>報酬率（含息）{{ formatPercent(m.return_rate) }} · XIRR {{ formatPercent(m.xirr) }}</span>
          <span v-if="m.currency === 'USD' && m.total_value_twd !== null" data-testid="market-twd">{{ money(m.total_value_twd) }}</span>
        </div>
        <template v-for="it in m.items" :key="it.instrument_id ?? it.account_id">
          <RouterLink
            v-if="it.kind === 'holding'"
            :to="`/investments/${encodeURIComponent(it.instrument_id ?? '')}`"
            class="hold indent"
            data-testid="holding-row"
          >
            <div class="line">
              <span class="who">
                <span class="symbol" data-testid="row-symbol">{{ it.symbol }}</span>
                <span class="pill" :class="rateClass(it.return_rate ?? null)" data-testid="row-pill">{{ signedRate(it.return_rate ?? null) }}</span>
              </span>
              <span class="val">
                <span class="num" data-testid="row-value">{{ money(it.market_value, m.currency) }}</span>
                <Icon name="forward" size="sm" class="chev" aria-hidden="true" />
              </span>
            </div>
            <div class="line sub">
              <span class="num" data-testid="row-detail">{{ detail(it, m.currency) }}</span>
              <span class="num pnl" :class="amountClass(it.unrealized ?? null, m.currency)" data-testid="row-pnl">{{ signedAmount(it.unrealized ?? null, m.currency) }}</span>
            </div>
          </RouterLink>
          <div v-else class="cash indent line" data-testid="cash-row">
            <span>現金 · {{ it.name }}</span>
            <span class="num">{{ money(it.market_value, m.currency) }}</span>
          </div>
        </template>
        <template v-if="m.closed.length > 0">
          <button
            type="button"
            class="closed-toggle indent tap"
            :aria-expanded="!!closedOpen[m.market]"
            data-testid="closed-toggle"
            @click="closedOpen[m.market] = !closedOpen[m.market]"
          >已出清 {{ m.closed.length }} 檔</button>
          <div v-if="closedOpen[m.market]" class="closed-list indent">
            <RouterLink
              v-for="c in m.closed"
              :key="c.instrument_id"
              :to="`/investments/${encodeURIComponent(c.instrument_id)}`"
              class="closed-link tap"
              data-testid="closed-link"
            >{{ c.symbol }}</RouterLink>
          </div>
        </template>
      </div>
    </Card>
  </div>
</template>

<style scoped>
.stack { display: flex; flex-direction: column; gap: 12px; }
.head, .line { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.title { font-size: var(--fs-body); font-weight: 600; }
.label { font-size: var(--fs-sm); color: var(--text-muted); }
.total { font-size: var(--fs-xl); font-weight: 700; }
.totals { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; margin: 12px 0 4px; }
.num { font-variant-numeric: tabular-nums; }
.sub { font-size: var(--fs-sm); color: var(--text-muted); }
.group + .group { margin-top: 18px; }
.gtitle { display: flex; justify-content: space-between; gap: 12px; padding: 4px 0 6px; font-size: var(--fs-body); font-weight: 600; border-bottom: 1px solid var(--border); }
.rates { padding: 6px 0 2px; }
.indent { padding-left: 12px; }
.hold { display: flex; flex-direction: column; gap: 2px; padding-top: 8px; padding-bottom: 8px; min-height: var(--tap); color: inherit; text-decoration: none; font-size: var(--fs-body); }
.who { display: flex; align-items: center; gap: 8px; min-width: 0; }
.symbol { font-weight: 600; }
.pill { padding: 0 8px; border-radius: var(--radius-tag); font-size: var(--fs-xs); font-variant-numeric: tabular-nums; background: var(--bg-subtle); color: var(--text-muted); }
.pill.pos { background: var(--accent-soft); color: var(--accent); }
.pill.neg { background: var(--danger-soft); color: var(--danger); }
.val { display: flex; align-items: center; gap: 4px; }
.chev { color: var(--text-muted); flex-shrink: 0; }
.pnl { margin-right: calc(var(--icon-sm) + 4px); }
.pnl.pos { color: var(--accent); }
.pnl.neg { color: var(--danger); }
.cash { padding-top: 8px; padding-bottom: 8px; font-size: var(--fs-body); }
.closed-toggle { display: block; width: 100%; background: none; border: 0; font: inherit; font-size: var(--fs-md); color: var(--text-muted); text-align: left; cursor: pointer; }
.closed-list { display: flex; flex-wrap: wrap; gap: 4px 16px; }
.closed-link { display: inline-flex; align-items: center; color: var(--accent); font-weight: 600; text-decoration: none; }
.link { display: inline-flex; align-items: center; background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; text-decoration: none; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.warn { margin: 6px 0 0; padding: 6px 10px; font-size: var(--fs-md); background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: var(--fs-md); margin: 6px 0 0; }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
