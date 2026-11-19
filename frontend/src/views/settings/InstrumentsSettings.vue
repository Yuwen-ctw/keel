<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/notice'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import Button from '../../components/Button.vue'
import FormField from '../../components/FormField.vue'
import Sheet from '../../components/Sheet.vue'

interface Instrument {
  id: string
  symbol: string
  market: string
  currency: string
  asset_class: string
  name: string
  status: string
}

const CLASSES: Record<string, string> = { equity: '股票', bond: '債券' }
const MARKETS: Record<string, string> = { TW: '台股', US: '美股' }

const list = useResource(async () => (await api<{ items: Instrument[] }>('GET', '/v1/instruments')).items)
const items = computed(() => list.data.value ?? [])
const actionError = ref('')

const show = ref(false)
const f = reactive({ symbol: '', market: 'TW', asset_class: 'equity', name: '' })
// 幣別由市場決定（台股 TWD、美股 USD）
const currency = computed(() => (f.market === 'US' ? 'USD' : 'TWD'))
const form = useFormErrors(['symbol', 'market', 'currency', 'asset_class', 'name'])
function open() {
  Object.assign(f, { symbol: '', market: 'TW', asset_class: 'equity', name: '' })
  form.clear()
  show.value = true
}
async function submit() {
  const ok = await form.run(() =>
    api('POST', '/v1/instruments', {
      symbol: f.symbol,
      market: f.market,
      currency: currency.value,
      asset_class: f.asset_class,
      name: f.name,
    }),
  )
  if (ok) {
    show.value = false
    await list.reload()
  }
}

async function setStatus(i: Instrument, status: 'active' | 'archived') {
  actionError.value = ''
  try {
    await api('PATCH', `/v1/instruments/${i.id}`, { status })
    await list.reload()
  } catch (e) {
    actionError.value = errorMessage(e)
  }
}
</script>

<template>
  <div class="st-page">
    <div class="st-bar">
      <p class="st-muted">投資交易使用的標的；代號與市場建立後不能修改。</p>
      <Button data-testid="add-instrument" @click="open">新增標的</Button>
    </div>

    <p v-if="actionError" class="st-err" role="alert">{{ actionError }}</p>
    <p v-if="list.error.value" class="st-err" role="alert">
      {{ list.error.value.message }}
      <button type="button" class="st-link" @click="list.reload()">重試</button>
    </p>
    <p v-else-if="!list.data.value" class="st-muted">載入中…</p>
    <p v-else-if="items.length === 0" class="st-muted">還沒有投資標的</p>
    <ul v-else class="st-list">
      <li v-for="i in items" :key="i.id" class="st-row" data-testid="instrument-row">
        <div class="st-main">
          <span>{{ i.symbol }}　{{ i.name }}</span>
          <span class="st-sub">{{ MARKETS[i.market] ?? i.market }}　{{ i.currency }}　{{ CLASSES[i.asset_class] ?? i.asset_class }}</span>
        </div>
        <span class="st-badge" :class="{ off: i.status !== 'active' }">{{ i.status === 'active' ? '使用中' : '已封存' }}</span>
        <button
          v-if="i.status === 'active'"
          type="button"
          class="st-link danger"
          data-testid="archive-instrument"
          :aria-label="`封存 ${i.symbol}`"
          @click="setStatus(i, 'archived')"
        >封存</button>
        <button v-else type="button" class="st-link" :aria-label="`恢復 ${i.symbol}`" @click="setStatus(i, 'active')">恢復</button>
      </li>
    </ul>

    <Sheet v-model="show" title="新增投資標的">
      <form class="st-form" novalidate @submit.prevent="submit">
        <p v-if="form.general.value" class="st-err" role="alert">{{ form.general.value }}</p>
        <FormField label="代號" :error="form.errors.symbol"><input v-model="f.symbol" type="text" maxlength="12" autocapitalize="characters" /></FormField>
        <FormField label="市場" :error="form.errors.market">
          <select v-model="f.market">
            <option v-for="(label, k) in MARKETS" :key="k" :value="k">{{ label }}</option>
          </select>
        </FormField>
        <p class="st-muted">幣別：{{ currency }}</p>
        <FormField label="類型" :error="form.errors.asset_class">
          <select v-model="f.asset_class">
            <option v-for="(label, k) in CLASSES" :key="k" :value="k">{{ label }}</option>
          </select>
        </FormField>
        <FormField label="名稱" :error="form.errors.name"><input v-model="f.name" type="text" maxlength="50" /></FormField>
        <Button type="submit" variant="primary" block :disabled="form.busy.value">建立</Button>
      </form>
    </Sheet>
  </div>
</template>
