<script setup lang="ts">
import { computed } from 'vue'
import { useCatalog, type Account } from '../../lib/catalog'
import { isLocked, tradeNeedsNew, type TradeLine } from '../../lib/financeLines'
import { useFieldModel } from './useFieldModel'

// 受控欄位區：目錄預設取自 useCatalog；外框表單可傳入同名 props 覆寫
const props = defineProps<{
  modelValue: TradeLine
  errors?: Record<string, string>
  locked?: string[]
  disabled?: boolean
  original?: Partial<TradeLine>
  accounts?: Account[]
  // 提供時，代號不在這個帳戶市場的已知標的內就要填名稱與類別；未提供則不顯示
  isKnown?: (accountId: string, symbol: string) => boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [TradeLine] }>()

// 目錄來源只在 setup 決定一次：這幾個目錄 props 不可在 undefined 與有值之間切換
const catalog = props.accounts ? null : useCatalog()
const accounts = computed(() => props.accounts ?? catalog?.accounts.data.value ?? [])

const { bind } = useFieldModel(props, (x) => emit('update:modelValue', x))
const accountId = bind('account_id')
const symbol = bind('symbol', (s) => s ?? '')
const name = bind('name', (n) => n ?? '')
const assetClass = bind('asset_class', (a) => a ?? '')
const quantity = bind('quantity')
const price = bind('price')
const fee = bind('fee')
const tax = bind('tax')
const note = bind('note')

const lk = (n: string) => isLocked(props.locked, n) || !!props.disabled
const err = (n: string) => props.errors?.[n]

const accountOptions = computed(() =>
  accounts.value.filter((a) => a.type === 'brokerage' && (a.status !== 'closed' || a.id === accountId.value)),
)
const currency = computed(() => accounts.value.find((a) => a.id === accountId.value)?.currency ?? null)
const cur = computed(() => (currency.value ? `（${currency.value}）` : ''))
const needsNew = computed(() => tradeNeedsNew(props.modelValue, props.isKnown))
</script>

<template>
  <div class="form">
    <label class="field">
      <span class="lbl">帳戶</span>
      <select v-model="accountId" name="account_id" :disabled="lk('account_id')" :aria-invalid="!!err('account_id')">
        <option v-for="a in accountOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
      <span v-if="err('account_id')" class="err" role="alert">{{ err('account_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">代號</span>
      <input v-model="symbol" type="text" name="symbol" :disabled="lk('symbol')" :aria-invalid="!!err('symbol')" />
      <span v-if="err('symbol')" class="err" role="alert">{{ err('symbol') }}</span>
    </label>
    <template v-if="needsNew">
      <label class="field">
        <span class="lbl">名稱</span>
        <input v-model="name" type="text" name="name" :disabled="lk('name')" :aria-invalid="!!err('name')" />
        <span v-if="err('name')" class="err" role="alert">{{ err('name') }}</span>
      </label>
      <label class="field">
        <span class="lbl">類別</span>
        <select v-model="assetClass" name="asset_class" :disabled="lk('asset_class')" :aria-invalid="!!err('asset_class')">
          <option value="" disabled>請選擇</option>
          <option value="equity">股票</option>
          <option value="bond">債券</option>
        </select>
        <span v-if="err('asset_class')" class="err" role="alert">{{ err('asset_class') }}</span>
      </label>
    </template>
    <label class="field">
      <span class="lbl">數量</span>
      <input v-model="quantity" type="text" inputmode="decimal" name="quantity" :disabled="lk('quantity')" :aria-invalid="!!err('quantity')" />
      <span v-if="err('quantity')" class="err" role="alert">{{ err('quantity') }}</span>
    </label>
    <label class="field">
      <span class="lbl">價格{{ cur }}</span>
      <input v-model="price" type="text" inputmode="decimal" name="price" :disabled="lk('price')" :aria-invalid="!!err('price')" />
      <span v-if="err('price')" class="err" role="alert">{{ err('price') }}</span>
    </label>
    <label class="field">
      <span class="lbl">手續費{{ cur }}</span>
      <input v-model="fee" type="text" inputmode="decimal" name="fee" :disabled="lk('fee')" :aria-invalid="!!err('fee')" />
      <span v-if="err('fee')" class="err" role="alert">{{ err('fee') }}</span>
    </label>
    <label class="field">
      <span class="lbl">稅{{ cur }}</span>
      <input v-model="tax" type="text" inputmode="decimal" name="tax" :disabled="lk('tax')" :aria-invalid="!!err('tax')" />
      <span v-if="err('tax')" class="err" role="alert">{{ err('tax') }}</span>
    </label>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
