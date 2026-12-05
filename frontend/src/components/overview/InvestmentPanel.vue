<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { useCachedResource } from '../../lib/useCachedResource'
import { todayTaipei } from '../../lib/dates'
import { formatMoney, formatPercent } from '../../lib/money'
import { onFirstData } from '../../lib/overviewNav'
import Card from '../Card.vue'

interface MarketItem {
  kind: 'holding' | 'account'; instrument_id?: string; account_id?: string; symbol?: string; name: string
  market_value: string | null; return_rate: string | null
}
interface Market {
  market: 'TW' | 'US'; currency: 'TWD' | 'USD'; total_value: string | null; total_value_twd: string | null
  return_rate: string | null; xirr: string | null; items: MarketItem[]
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
const money = (v: string | null, currency: 'TWD' | 'USD' = 'TWD') => (v === null ? '—' : formatMoney(v, { currency }))
// 負數以字串開頭的負號判斷；0 與 null 不上色
const isNeg = (r: string | null) => r !== null && /^-/.test(r) && formatPercent(r) !== '0%'
const isPos = (r: string | null) => r !== null && !/^-/.test(r) && formatPercent(r) !== '0%'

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
        <RouterLink to="/investments" class="link tap" data-testid="inv-detail">查看明細</RouterLink>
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

    <template v-if="summary.data.value">
      <Card v-for="m in summary.data.value.markets" :key="m.market" data-testid="market">
        <div class="line">
          <span class="title" data-testid="market-title">{{ MARKET_NAMES[m.market] }}</span>
          <span class="amt">
            <span class="title num" data-testid="market-total">{{ money(m.total_value, m.currency) }}</span>
            <span v-if="m.currency === 'USD' && m.total_value_twd !== null" class="sub num" data-testid="market-twd">{{ money(m.total_value_twd) }}</span>
          </span>
        </div>
        <div class="sub num rates" data-testid="market-rates">報酬率（含息）{{ formatPercent(m.return_rate) }} · XIRR {{ formatPercent(m.xirr) }}</div>
        <div
          v-for="it in m.items"
          :key="it.instrument_id ?? it.account_id ?? it.name"
          class="item line"
          data-testid="holding-row"
        >
          <div class="who">
            <div v-if="it.symbol" class="symbol" data-testid="row-symbol">{{ it.symbol }}</div>
            <div :class="it.symbol ? 'sub' : 'symbol'">{{ it.name }}</div>
          </div>
          <div class="amt">
            <span class="num" data-testid="row-value">{{ money(it.market_value, m.currency) }}</span>
            <span class="sub num" :class="{ neg: isNeg(it.return_rate), pos: isPos(it.return_rate) }" data-testid="row-rate">{{ formatPercent(it.return_rate) }}</span>
          </div>
        </div>
      </Card>
    </template>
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
.amt { display: flex; flex-direction: column; align-items: flex-end; }
.item { margin-top: 0; padding: 12px 0; border-bottom: 1px solid var(--border); font-size: var(--fs-body); }
.item:last-child { border-bottom: 0; padding-bottom: 0; }
.rates + .item { margin-top: 8px; border-top: 1px solid var(--border); }
.who { flex: 1; min-width: 0; }
.symbol { font-weight: 600; }
.pos { color: var(--accent); }
.neg { color: var(--danger); }
.link { display: inline-flex; align-items: center; background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; text-decoration: none; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.warn { margin: 6px 0 0; padding: 6px 10px; font-size: var(--fs-md); background: var(--warn-bg); color: var(--warn-text); border-radius: var(--radius-control); }
.err { color: var(--danger); font-size: var(--fs-md); margin: 6px 0 0; }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
