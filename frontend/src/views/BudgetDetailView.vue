<script setup lang="ts">
import Icon from '../components/Icon.vue'
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { goBackOr } from '../lib/overviewNav'
import { api } from '../lib/api'
import { useResource } from '../lib/useResource'
import { formatDateY, todayTaipei } from '../lib/dates'
import { formatMoney, type Currency } from '../lib/money'
import Card from '../components/Card.vue'

interface Entry {
  entry_id: string
  event_id: string
  date: string
  kind: 'allocation' | 'withdrawal' | 'move' | 'auto_deduction'
  amount: string
  balance_after: string
  note: string
  source_type: string
  expense: { item: string; merchant: string; category_name: string } | null
}
interface Result {
  budget: { id: string; name: string; currency: Currency; balance: string }
  opening: string
  items: Entry[]
}

const pad = (n: number) => String(n).padStart(2, '0')
function monthEnd(y: number, m: number): string {
  return `${y}-${pad(m)}-${pad(new Date(Date.UTC(y, m, 0)).getUTCDate())}`
}

const route = useRoute()
const router = useRouter()
const today = todayTaipei()
const curY = Number(today.slice(0, 4))
const curM = Number(today.slice(5, 7))
const all = ref(false)
const ym = ref({ y: curY, m: curM })
const isCurrent = computed(() => ym.value.y === curY && ym.value.m === curM)

function shift(n: number) {
  const idx = ym.value.y * 12 + (ym.value.m - 1) + n
  ym.value = { y: Math.floor(idx / 12), m: (idx % 12) + 1 }
}

const res = useResource(() => {
  const id = encodeURIComponent(String(route.params.id))
  if (all.value) return api<Result>('GET', `/v1/budgets/${id}/entries`)
  const { y, m } = ym.value
  return api<Result>('GET', `/v1/budgets/${id}/entries?from=${y}-${pad(m)}-01&to=${monthEnd(y, m)}`)
})
watch([all, ym], () => void res.reload())

const cur = computed(() => res.data.value?.budget.currency)

function describe(e: Entry): string {
  if (e.expense) {
    return [e.expense.item || e.expense.merchant, e.expense.category_name].filter(Boolean).join('・')
  }
  if (e.note) return e.note
  if (e.kind === 'allocation' && e.source_type === 'import') return '期初（Excel 匯入）'
  return e.kind === 'move' ? '移轉' : e.kind === 'allocation' ? '撥入' : '扣款'
}
</script>

<template>
  <section class="page">
    <header class="head">
      <button type="button" class="back tap" aria-label="回總覽" @click="goBackOr(router, '/overview')"><Icon name="back" /></button>
      <h1 class="title" data-testid="bd-name">{{ res.data.value?.budget.name ?? '預算' }}</h1>
      <span v-if="res.data.value" class="bal" :class="{ over: res.data.value.budget.balance.startsWith('-') }" data-testid="bd-balance">
        {{ res.data.value.budget.balance.startsWith('-') ? '超支 ' + formatMoney(res.data.value.budget.balance.slice(1), { currency: cur }) : formatMoney(res.data.value.budget.balance, { currency: cur }) }}
      </span>
    </header>

    <div class="switch">
      <template v-if="!all">
        <button class="nav tap" type="button" aria-label="上個月" @click="shift(-1)"><Icon name="back" /></button>
        <span class="month" data-testid="bd-month">{{ ym.y }}/{{ pad(ym.m) }}</span>
        <button class="nav tap" type="button" aria-label="下個月" :disabled="isCurrent" @click="shift(1)"><Icon name="forward" /></button>
      </template>
      <span v-else class="month">全部</span>
      <button class="link tap" type="button" data-testid="bd-all" @click="all = !all">{{ all ? '依月份' : '全部' }}</button>
    </div>

    <Card>
      <p v-if="res.error.value" class="err" role="alert">
        載入失敗 <button class="link tap" type="button" @click="res.reload()">重試</button>
      </p>
      <template v-else-if="res.data.value">
        <p v-if="!all" class="opening" data-testid="bd-opening">月初餘額 {{ formatMoney(res.data.value.opening, { currency: cur }) }}</p>
        <div v-if="res.data.value.items.length === 0" class="muted" data-testid="bd-empty">
          <template v-if="all">沒有異動</template>
          <template v-else>
            {{ isCurrent ? '本月' : '該月' }}沒有異動
            <button class="link tap" type="button" data-testid="bd-empty-all" @click="all = true">查看全部明細</button>
          </template>
        </div>
        <ul v-else class="list">
          <li v-for="e in res.data.value.items" :key="e.entry_id" class="item" data-testid="bd-row">
            <span class="date">{{ formatDateY(e.date, today) }}</span>
            <span class="desc">{{ describe(e) }}</span>
            <span class="amt" :class="{ neg: e.amount.startsWith('-') }">{{ formatMoney(e.amount, { sign: true, currency: cur }) }}</span>
            <span class="after" data-testid="bd-after">{{ formatMoney(e.balance_after, { currency: cur }) }}</span>
          </li>
        </ul>
      </template>
      <p v-else class="muted">載入中…</p>
    </Card>
    <p class="foot">明細從開始使用 App 那天起；更早的變化請看 Excel。</p>
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; }
.head { display: flex; align-items: center; gap: 8px; padding: 0 4px 8px; }
.title { font-size: var(--fs-xl); font-weight: 700; margin: 0; flex: 1; }
.bal { font-size: var(--fs-xl); font-weight: 700; font-variant-numeric: tabular-nums; }
.over { color: var(--danger); }
.back, .nav { background: none; border: 0; font-size: var(--fs-2xl); color: var(--accent); text-decoration: none; display: inline-flex; align-items: center; justify-content: center; cursor: pointer; }
.nav:disabled { color: var(--text-muted); opacity: 0.4; cursor: default; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.switch { display: flex; align-items: center; justify-content: center; gap: 8px; padding-bottom: 8px; }
.month { font-size: var(--fs-body); font-weight: 600; min-width: 80px; text-align: center; font-variant-numeric: tabular-nums; }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.list { list-style: none; margin: 0; padding: 0; }
.item { display: grid; grid-template-columns: auto 1fr auto auto; gap: 8px; align-items: baseline; padding: 8px 0; border-bottom: 1px solid var(--border); font-size: var(--fs-body-sm); }
.item:last-child { border-bottom: 0; }
.date { color: var(--text-muted); font-size: var(--fs-sm); min-width: 44px; white-space: nowrap; }
.amt, .after { font-variant-numeric: tabular-nums; text-align: right; }
.after { min-width: 64px; color: var(--text-muted); font-size: var(--fs-sm); }
.neg { color: var(--danger); }
.err { color: var(--danger); font-size: var(--fs-md); margin: 0; }
.opening { margin: 0 0 6px; font-size: var(--fs-md); color: var(--text-muted); font-variant-numeric: tabular-nums; }
.muted { margin: 0; font-size: var(--fs-md); color: var(--text-muted); }
.foot { margin: 12px 4px 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
