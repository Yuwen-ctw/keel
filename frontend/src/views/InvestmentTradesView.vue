<script setup lang="ts">
import Icon from '../components/Icon.vue'
import { computed, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { goBackOr } from '../lib/overviewNav'
import { api } from '../lib/api'
import { useResource } from '../lib/useResource'
import { formatDateY } from '../lib/dates'
import { formatMoney, formatPrice } from '../lib/money'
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

const route = useRoute()
const router = useRouter()
const id = computed(() => String(route.params.instrumentId ?? ''))

const instrument = useResource(() => api<Instrument>('GET', `/v1/instruments/${encodeURIComponent(id.value)}`))
const trades = useResource(() =>
  api<{ items: Trade[] }>('GET', `/v1/investments/trades?instrument_id=${encodeURIComponent(id.value)}`),
)

// 不存在（404）或 ID 格式錯誤（400）都視為找不到
const notFound = computed(() => {
  const e = instrument.error.value
  return !!e && (e.status === 404 || e.status === 400)
})
const failed = computed(() => (instrument.error.value && !notFound.value) || trades.error.value)
function retry() {
  void instrument.reload()
  void trades.reload()
}

const cur = computed(() => (instrument.data.value?.currency === 'USD' ? 'USD' : 'TWD'))
const money = (s: string) => formatMoney(s, { currency: cur.value })
const abs = (s: string) => (s.startsWith('-') ? s.slice(1) : s)
// 股數：買為 +、賣為 −
const qty = (s: string) => (s.startsWith('-') ? '−' + s.slice(1) : '+' + s)
const isSell = (t: Trade) => t.quantity.startsWith('-')
const amountLabel = (t: Trade) => (t.note.startsWith('持股校正') ? '校正' : isSell(t) ? '收到' : '支付')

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
      <h1 class="title">{{ instrument.data.value ? `${instrument.data.value.symbol} ${instrument.data.value.name}` : '交易紀錄' }}</h1>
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
      <p v-else-if="!trades.data.value || !instrument.data.value" class="muted">載入中…</p>
      <p v-else-if="trades.data.value.items.length === 0" class="muted">尚無交易</p>
      <template v-else>
        <Card v-for="t in trades.data.value.items" :key="t.trade_id">
          <div class="row">
            <strong>{{ formatDateY(t.date) }}</strong>
            <span class="num" data-testid="t-amount">{{ amountLabel(t) }} {{ money(abs(t.amount)) }}</span>
          </div>
          <div class="sub" data-testid="t-line">
            {{ t.account_name }} · 股數 {{ qty(t.quantity) }} · 成交價 {{ formatPrice(t.price, { currency: cur }) }}
          </div>
          <div class="sub">手續費 {{ money(t.fee) }} · 交易稅 {{ money(t.tax) }}</div>
          <div v-if="t.note" class="sub" data-testid="t-note">{{ t.note }}</div>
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
.title { font-size: var(--fs-2xl); font-weight: 700; margin: 0; flex: 1; }
.back { background: none; border: 0; font-size: var(--fs-2xl); color: var(--accent); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.stack { display: flex; flex-direction: column; gap: 12px; }
.row { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.sub { font-size: var(--fs-sm); color: var(--text-muted); font-variant-numeric: tabular-nums; }
.num { font-variant-numeric: tabular-nums; }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.err { color: var(--danger); font-size: var(--fs-md); margin: 6px 0 0; }
.muted { margin: 6px 0 0; font-size: var(--fs-sm); color: var(--text-muted); }
</style>
