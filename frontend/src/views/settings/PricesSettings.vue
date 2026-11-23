<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { api } from '../../lib/api'
import { todayTaipei } from '../../lib/dates'
import { formatPrice } from '../../lib/money'
import { errorMessage } from '../../lib/notice'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import Button from '../../components/Button.vue'
import FormField from '../../components/FormField.vue'
import Sheet from '../../components/Sheet.vue'

interface ManualPrice {
  id: string
  kind: 'price' | 'fx'
  market: string | null
  symbol: string
  date: string
  value: string
  note: string | null
}
interface Instrument {
  id: string
  symbol: string
  market: string
  name: string
  status: string
}

const prices = useResource(async () => (await api<{ items: ManualPrice[] }>('GET', '/v1/manual-prices')).items)
const instruments = useResource(async () => (await api<{ items: Instrument[] }>('GET', '/v1/instruments')).items)
const choices = computed(() => (instruments.data.value ?? []).filter((i) => i.status === 'active'))
const items = computed(() => prices.data.value ?? [])
const loadError = computed(() => prices.error.value ?? instruments.error.value)
function retry() {
  void prices.reload()
  void instruments.reload()
}

function title(p: ManualPrice): string {
  if (p.kind === 'fx') return '美元匯率（USD/TWD）'
  const name = instruments.data.value?.find((i) => i.market === p.market && i.symbol === p.symbol)?.name
  return name ? `${p.symbol}　${name}` : p.symbol
}

const show = ref(false)
const f = reactive({ kind: 'price', instrument: '', date: '', value: '', note: '' })
const form = useFormErrors(['kind', 'market', 'symbol', 'date', 'value', 'note'])
const instrumentError = ref('')
function open() {
  Object.assign(f, { kind: 'price', instrument: '', date: todayTaipei(), value: '', note: '' })
  instrumentError.value = ''
  form.clear()
  show.value = true
}
async function submit() {
  form.clear()
  instrumentError.value = ''
  let body: Record<string, string>
  if (f.kind === 'fx') {
    body = { kind: 'fx', symbol: 'USDTWD', date: f.date, value: f.value }
  } else {
    const ins = choices.value.find((i) => i.id === f.instrument)
    if (!ins) {
      instrumentError.value = '請選擇標的'
      return
    }
    body = { kind: 'price', market: ins.market, symbol: ins.symbol, date: f.date, value: f.value }
  }
  if (f.note.trim()) body.note = f.note.trim()
  const ok = await form.run(() => api('POST', '/v1/manual-prices', body))
  if (ok) {
    show.value = false
    await prices.reload()
  }
}

const target = ref<ManualPrice | null>(null)
const confirmOpen = computed({
  get: () => target.value !== null,
  set: (v: boolean) => {
    if (!v) target.value = null
  },
})
const actionError = ref('')
async function remove() {
  const t = target.value
  if (!t) return
  actionError.value = ''
  try {
    await api('DELETE', `/v1/manual-prices/${t.id}`)
    target.value = null
    await prices.reload()
  } catch (e) {
    target.value = null
    actionError.value = errorMessage(e)
  }
}
</script>

<template>
  <div class="st-page">
    <div class="st-bar">
      <p class="st-muted">自動價格抓不到或不準時，可自行輸入；只有你自己看得到。同一天有自動價格時，以手動價格為準。</p>
      <Button data-testid="add-price" @click="open">新增手動價格</Button>
    </div>

    <p v-if="actionError" class="st-err" role="alert">{{ actionError }}</p>
    <p v-if="loadError" class="st-err" role="alert">
      {{ loadError.message }}
      <button type="button" class="st-link" @click="retry">重試</button>
    </p>
    <p v-else-if="!prices.data.value" class="st-muted">載入中…</p>
    <p v-else-if="items.length === 0" class="st-muted">還沒有手動價格</p>
    <ul v-else class="st-list">
      <li v-for="p in items" :key="p.id" class="st-row" data-testid="price-row">
        <div class="st-main">
          <span>{{ title(p) }}　{{ formatPrice(p.value) }}</span>
          <span class="st-sub">{{ p.date }}<template v-if="p.note">　{{ p.note }}</template></span>
        </div>
        <button
          type="button"
          class="st-link danger"
          data-testid="delete-price"
          :aria-label="`刪除 ${title(p)} ${p.date}`"
          @click="target = p"
        >刪除</button>
      </li>
    </ul>

    <Sheet v-model="show" title="新增手動價格">
      <form class="st-form" novalidate @submit.prevent="submit">
        <p v-if="form.general.value" class="st-err" role="alert">{{ form.general.value }}</p>
        <FormField label="類型" :error="form.errors.kind">
          <select v-model="f.kind">
            <option value="price">標的價格</option>
            <option value="fx">美元匯率</option>
          </select>
        </FormField>
        <FormField v-if="f.kind === 'price'" label="標的" :error="instrumentError || form.errors.symbol || form.errors.market">
          <select v-model="f.instrument">
            <option value="">請選擇</option>
            <option v-for="i in choices" :key="i.id" :value="i.id">{{ i.symbol }}　{{ i.name }}</option>
          </select>
        </FormField>
        <FormField label="日期" :error="form.errors.date"><input v-model="f.date" type="date" /></FormField>
        <FormField label="價格" :error="form.errors.value"><input v-model="f.value" type="text" inputmode="decimal" /></FormField>
        <FormField label="備註" :error="form.errors.note"><input v-model="f.note" type="text" maxlength="100" /></FormField>
        <Button type="submit" variant="primary" block :disabled="form.busy.value">建立</Button>
      </form>
    </Sheet>

    <Sheet v-model="confirmOpen" title="刪除手動價格">
      <div class="st-form">
        <p v-if="target">確定要刪除「{{ title(target) }}　{{ target.date }}　{{ target.value }}」嗎？</p>
        <Button variant="danger" block data-testid="confirm-delete" @click="remove">確定刪除</Button>
        <Button block @click="target = null">取消</Button>
      </div>
    </Sheet>
  </div>
</template>
