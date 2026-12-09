<script setup lang="ts">
import { computed } from 'vue'
import { catalogList, useCatalog, type Account } from '../../lib/catalog'
import { isLocked, tradeNeedsNew, type TradeLine } from '../../lib/financeLines'
import { catalogCtx } from '../../lib/items/ctx'
import { tradeDef } from '../../lib/items/finance'
import ItemField from '../ItemField.vue'
import { useFieldModel, useOriginal } from './useFieldModel'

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

const { set, bind } = useFieldModel(props, (x) => emit('update:modelValue', x))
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

// 原值比對：帳戶名稱與價格幣別依帳戶清單（外框傳入的清單視為已載入）
const ctx = computed(() => catalogCtx({ accounts: props.accounts ?? (catalog ? catalogList(catalog.accounts) : null) }))
const { mark, restore } = useOriginal({
  value: () => props.modelValue,
  original: () => props.original,
  set,
  def: () => tradeDef,
  ctx: () => ctx.value,
})

const accountOptions = computed(() =>
  accounts.value.filter((a) => a.type === 'brokerage' && (a.status !== 'closed' || a.id === accountId.value)),
)
const currency = computed(() => accounts.value.find((a) => a.id === accountId.value)?.currency ?? null)
const cur = computed(() => (currency.value ? `（${currency.value}）` : ''))
const needsNew = computed(() => tradeNeedsNew(props.modelValue, props.isKnown))
// 顯示在欄位下的錯誤鍵（依目前顯示的欄位）：其餘錯誤由彈窗顯示在表單上方
defineExpose({
  errorKeys: computed(() => ['account_id', 'symbol', 'quantity', 'price', 'fee', 'tax', 'note', ...(needsNew.value ? ['name', 'asset_class'] : [])]),
})
</script>

<template>
  <div class="form">
    <ItemField class="field" label="帳戶" :error="err('account_id')" :original="mark('account_id')" :disabled="lk('account_id')" @restore="restore('account_id')">
      <select v-model="accountId" name="account_id" :disabled="lk('account_id')" :aria-invalid="!!err('account_id')">
        <option v-for="a in accountOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
    </ItemField>
    <ItemField class="field" label="代號" :error="err('symbol')" :original="mark('symbol')" :disabled="lk('symbol')" @restore="restore('symbol')">
      <input v-model="symbol" type="text" name="symbol" :disabled="lk('symbol')" :aria-invalid="!!err('symbol')" />
    </ItemField>
    <template v-if="needsNew">
      <ItemField class="field" label="名稱" :error="err('name')" :original="mark('name')" :disabled="lk('name')" @restore="restore('name')">
        <input v-model="name" type="text" name="name" :disabled="lk('name')" :aria-invalid="!!err('name')" />
      </ItemField>
      <ItemField class="field" label="類別" :error="err('asset_class')" :original="mark('asset_class')" :disabled="lk('asset_class')" @restore="restore('asset_class')">
        <select v-model="assetClass" name="asset_class" :disabled="lk('asset_class')" :aria-invalid="!!err('asset_class')">
          <option value="" disabled>請選擇</option>
          <option value="equity">股票</option>
          <option value="bond">債券</option>
        </select>
      </ItemField>
    </template>
    <ItemField class="field" label="數量" :error="err('quantity')" :original="mark('quantity')" :disabled="lk('quantity')" @restore="restore('quantity')">
      <input v-model="quantity" type="text" inputmode="decimal" name="quantity" :disabled="lk('quantity')" :aria-invalid="!!err('quantity')" />
    </ItemField>
    <ItemField class="field" :label="`價格${cur}`" :error="err('price')" :original="mark('price')" :disabled="lk('price')" @restore="restore('price')">
      <input v-model="price" type="text" inputmode="decimal" name="price" :disabled="lk('price')" :aria-invalid="!!err('price')" />
    </ItemField>
    <ItemField class="field" :label="`手續費${cur}`" :error="err('fee')" :original="mark('fee')" :disabled="lk('fee')" @restore="restore('fee')">
      <input v-model="fee" type="text" inputmode="decimal" name="fee" :disabled="lk('fee')" :aria-invalid="!!err('fee')" />
    </ItemField>
    <ItemField class="field" :label="`稅${cur}`" :error="err('tax')" :original="mark('tax')" :disabled="lk('tax')" @restore="restore('tax')">
      <input v-model="tax" type="text" inputmode="decimal" name="tax" :disabled="lk('tax')" :aria-invalid="!!err('tax')" />
    </ItemField>
    <ItemField class="field" label="備註" :error="err('note')" :original="mark('note')" :disabled="lk('note')" @restore="restore('note')">
      <input v-model="note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
    </ItemField>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
