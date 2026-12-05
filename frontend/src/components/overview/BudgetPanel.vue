<script setup lang="ts">
import { computed } from 'vue'
import { useCachedResource } from '../../lib/useCachedResource'
import { todayTaipei } from '../../lib/dates'
import { formatMoney, negateMoney, sumMoney, type Currency } from '../../lib/money'
import { budgetUsage } from '../../lib/budgetUsage'
import { onFirstData, type BudgetPeriod } from '../../lib/overviewNav'
import Card from '../Card.vue'
import Icon from '../Icon.vue'

interface BudgetRow { budget_id: string; name: string; currency: Currency; balance: string; period_in: string; period_out: string }
interface Budgets { budgets: BudgetRow[]; from: string; to: string; excluded: { draft_count: number } }

const periods: { key: BudgetPeriod; label: string }[] = [
  { key: 'month', label: '本月' },
  { key: 'year', label: '今年' },
]

const today = todayTaipei()
// 期間由總覽記在網址
const props = defineProps<{ period: BudgetPeriod }>()
const emit = defineEmits<{ 'update:period': [BudgetPeriod]; ready: [] }>()
const budgets = useCachedResource<Budgets>(() =>
  props.period === 'month'
    ? `/v1/reports/budgets?as_of=${today}&month=${today.slice(0, 7)}`
    : `/v1/reports/budgets?as_of=${today}&year=${today.slice(0, 4)}`,
)
onFirstData(() => budgets.data.value, () => emit('ready'))

const periodText = computed(() =>
  props.period === 'month'
    ? `${today.slice(0, 4)} 年 ${Number(today.slice(5, 7))} 月`
    : `${today.slice(0, 4)}/01/01 – ${today.slice(5, 7)}/${today.slice(8, 10)}`,
)

// 合計依幣別分列，台幣在前，不換算
const totals = computed(() => {
  const rows = budgets.data.value?.budgets ?? []
  const currencies = [...new Set(rows.map((b) => b.currency))].sort((a, b) => (a === 'TWD' ? -1 : b === 'TWD' ? 1 : a.localeCompare(b)))
  return currencies.map((currency) => {
    const items = rows.filter((b) => b.currency === currency)
    return {
      currency,
      in: sumMoney(items.map((b) => b.period_in)),
      out: sumMoney(items.map((b) => b.period_out)),
    }
  })
})

const rows = computed(() =>
  (budgets.data.value?.budgets ?? []).map((b) => {
    const over = b.balance.startsWith('-')
    const fmt = (s: string) => formatMoney(s, { currency: b.currency })
    return {
      ...b,
      over,
      balanceText: over ? `超支 ${fmt(negateMoney(b.balance))}` : `餘額 ${fmt(b.balance)}`,
      flowText: `支出 ${fmt(b.period_out)} · 撥入 ${fmt(b.period_in)}`,
      usage: budgetUsage(b.period_out, b.balance),
    }
  }),
)
</script>

<template>
  <Card>
    <div class="head">
      <div class="chips" role="group" aria-label="期間">
        <button
          v-for="p in periods"
          :key="p.key"
          type="button"
          class="chip"
          :aria-pressed="props.period === p.key"
          @click="emit('update:period', p.key)"
        >{{ p.label }}</button>
      </div>
      <span class="period" data-testid="period-text">{{ periodText }}</span>
    </div>

    <p v-if="budgets.error.value" class="err" role="alert">
      載入失敗 <button class="link tap" type="button" @click="budgets.reload()">重試</button>
    </p>
    <template v-else-if="budgets.data.value">
      <p v-if="rows.length === 0" class="muted">尚無預算</p>
      <template v-else>
        <div class="totals">
          <div>
            <div class="label">撥入</div>
            <div v-for="t in totals" :key="t.currency" class="total" data-testid="sum-in">{{ formatMoney(t.in, { currency: t.currency }) }}</div>
          </div>
          <div>
            <div class="label">支出</div>
            <div v-for="t in totals" :key="t.currency" class="total" data-testid="sum-out">{{ formatMoney(t.out, { currency: t.currency }) }}</div>
          </div>
        </div>
        <RouterLink v-for="b in rows" :key="b.budget_id" :to="`/budgets/${b.budget_id}`" class="item">
          <div class="line">
            <span class="name">{{ b.name }}</span>
            <span class="num" :class="{ over: b.over }" data-testid="balance">{{ b.balanceText }}</span>
            <Icon name="forward" size="sm" class="chev" />
          </div>
          <div class="bar" aria-hidden="true">
            <div class="fill" :class="{ over: b.usage.over }" :style="{ width: `${b.usage.width}%` }" data-testid="bar" />
          </div>
          <div class="line sub">
            <span class="num" :class="{ over: b.usage.over }" data-testid="used">已用 {{ b.usage.pct === null ? '—' : `${b.usage.pct}%` }}</span>
            <span class="num" data-testid="flow">{{ b.flowText }}</span>
          </div>
        </RouterLink>
      </template>
      <p v-if="budgets.data.value.excluded.draft_count > 0" class="muted">
        另有 {{ budgets.data.value.excluded.draft_count }} 筆草稿未計入
      </p>
    </template>
    <p v-else class="muted">載入中…</p>
  </Card>
</template>

<style scoped>
.head { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.chips { display: flex; gap: 6px; }
.chip { min-height: var(--tap); padding: 0 14px; border: 1px solid var(--border-strong); border-radius: var(--radius-tag); background: var(--bg); color: var(--text); font: inherit; font-size: var(--fs-md); cursor: pointer; }
.chip[aria-pressed='true'] { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
.period { font-size: var(--fs-sm); color: var(--text-muted); font-variant-numeric: tabular-nums; }
.totals { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; margin: 20px 0 8px; }
.label { font-size: var(--fs-sm); color: var(--text-muted); }
.total { font-size: var(--fs-xl); font-weight: 700; font-variant-numeric: tabular-nums; }
.item { display: block; padding: 16px 0; border-bottom: 1px solid var(--border); color: inherit; text-decoration: none; }
.item:last-of-type { border-bottom: 0; }
.line { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.name { flex: 1; min-width: 0; font-size: var(--fs-body); font-weight: 600; }
.num { font-variant-numeric: tabular-nums; }
.chev { color: var(--text-muted); }
.bar { height: 6px; margin-top: 10px; border-radius: 3px; background: var(--border); overflow: hidden; }
.fill { height: 100%; background: var(--accent); border-radius: 3px; }
.fill.over { background: var(--danger); }
.sub { margin-top: 6px; font-size: var(--fs-sm); color: var(--text-muted); }
.over { color: var(--danger); }
.link { display: inline-flex; align-items: center; background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.err { color: var(--danger); font-size: var(--fs-md); margin: 6px 0 0; }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
