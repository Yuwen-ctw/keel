<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../lib/api'
import { formatPrice } from '../../lib/money'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import Button from '../../components/Button.vue'
import FormField from '../../components/FormField.vue'
import Sheet from '../../components/Sheet.vue'

interface Quote {
  kind: 'price' | 'fx'
  market: string | null
  symbol: string
  name: string
  value: string | null
  date: string
  source: string
}
interface QuotesResult {
  prices: Quote[]
  fx: Quote[]
}

const quotes = useResource(() => api<QuotesResult>('GET', '/v1/quotes'))

const tab = ref<'price' | 'fx'>('price')
const TABS = [
  { key: 'price', label: '投資標的' },
  { key: 'fx', label: '匯率' },
] as const
const items = computed(() => (tab.value === 'price' ? quotes.data.value?.prices : quotes.data.value?.fx) ?? [])

const SOURCE_LABEL: Record<string, string> = { manual: '手動', twse: '證交所', tpex: '櫃買', yahoo: 'Yahoo' }
const sourceLabel = (s: string) => SOURCE_LABEL[s] ?? s

function title(q: Quote): string {
  return q.kind === 'fx' ? '美元匯率（USD/TWD）' : q.symbol
}

const show = ref(false)
const target = ref<Quote | null>(null)
const value = ref('')
const form = useFormErrors(['kind', 'market', 'symbol', 'value'])
function open(q: Quote) {
  target.value = q
  value.value = q.value ?? ''
  form.clear()
  show.value = true
}
async function submit() {
  const q = target.value
  if (!q) return
  const body: Record<string, string> =
    q.kind === 'fx'
      ? { kind: 'fx', symbol: q.symbol, value: value.value.trim() }
      : { kind: 'price', market: q.market ?? '', symbol: q.symbol, value: value.value.trim() }
  const ok = await form.run(() => api('PUT', '/v1/quotes', body))
  if (ok) {
    show.value = false
    await quotes.reload()
  }
}
</script>

<template>
  <div class="st-page">
    <div class="st-tabs" role="tablist" aria-label="價格與匯率">
      <button
        v-for="t in TABS"
        :key="t.key"
        type="button"
        role="tab"
        class="st-tab"
        :aria-selected="tab === t.key"
        @click="tab = t.key"
      >{{ t.label }}</button>
    </div>
    <p class="st-muted">點選一列可手動修改；修改後以今天的手動值為準，之後抓到更新的資料就會改用自動價格。</p>

    <p v-if="quotes.error.value" class="st-err" role="alert">
      {{ quotes.error.value.message }}
      <button type="button" class="st-link" @click="quotes.reload()">重試</button>
    </p>
    <p v-else-if="!quotes.data.value" class="st-muted">載入中…</p>
    <p v-else-if="items.length === 0" class="st-muted">目前沒有持有的標的</p>
    <ul v-else class="st-list">
      <li v-for="q in items" :key="`${q.kind}:${q.market ?? ''}:${q.symbol}`">
        <button type="button" class="st-row quote-row" data-testid="quote-row" @click="open(q)">
          <div class="st-main">
            <span>{{ title(q) }}<template v-if="q.name">　{{ q.name }}</template></span>
            <span v-if="q.value !== null" class="st-sub">{{ q.date }}　{{ sourceLabel(q.source) }}</span>
          </div>
          <span>{{ q.value !== null ? formatPrice(q.value) : '尚無價格' }}</span>
        </button>
      </li>
    </ul>

    <Sheet v-model="show" :title="`修改 ${target ? title(target) : ''}`">
      <form class="st-form" novalidate @submit.prevent="submit">
        <p v-if="form.general.value" class="st-err" role="alert">{{ form.general.value }}</p>
        <p class="st-muted">修改後以今天的手動值為準；之後抓到更新的資料就會改用自動價格。</p>
        <FormField label="價格" :error="form.errors.value || form.errors.symbol || form.errors.market || form.errors.kind">
          <input v-model="value" type="text" inputmode="decimal" />
        </FormField>
        <Button type="submit" variant="primary" block :disabled="form.busy.value">儲存</Button>
      </form>
    </Sheet>
  </div>
</template>

<style scoped>
.quote-row {
  width: 100%;
  text-align: left;
  cursor: pointer;
  flex-wrap: nowrap;
  justify-content: space-between;
  color: inherit;
  font: inherit;
}
.st-tab[aria-selected='true'] {
  background: var(--accent-soft);
  border-color: var(--accent);
  color: var(--accent-strong);
  font-weight: 600;
}
</style>
