<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import FormActions from './FormActions.vue'
import { applyLocked, isLocked } from '../lib/financeLines'
import type { Account } from '../lib/catalog'
import type { TradeLine } from '../lib/financeLines'

const props = defineProps<{
  line: TradeLine
  accounts: Account[]
  saving?: boolean
  locked?: string[]
  errors?: Record<string, string>
  // 提供時，代號不在這個帳戶市場的已知標的內就要填名稱與類別（手動新增用）；未提供則不顯示
  isKnown?: (accountId: string, symbol: string) => boolean
}>()
const emit = defineEmits<{
  submit: [line: TradeLine]
  cancel: []
}>()

const form = reactive({
  account_id: props.line.account_id,
  symbol: props.line.symbol ?? '',
  quantity: props.line.quantity,
  price: props.line.price,
  fee: props.line.fee,
  tax: props.line.tax,
  note: props.line.note,
  name: props.line.name ?? '',
  asset_class: props.line.asset_class ?? '',
})
const localErrors = ref<Record<string, string>>({})

const accountOptions = computed(() =>
  props.accounts.filter((a) => a.type === 'brokerage' && (a.status !== 'closed' || a.id === form.account_id)),
)

const currency = computed(() => props.accounts.find((a) => a.id === form.account_id)?.currency ?? null)
const cur = computed(() => (currency.value ? `（${currency.value}）` : ''))

const needsNew = computed(
  () => !!props.isKnown && form.symbol.trim() !== '' && !props.isKnown(form.account_id, form.symbol),
)

const lk = (name: string) => isLocked(props.locked, name)

function err(name: string): string | undefined {
  return localErrors.value[name] ?? props.errors?.[name]
}

function submit() {
  localErrors.value = {}
  if (!lk('quantity') && form.quantity.trim() === '') localErrors.value.quantity = '請輸入數量'
  if (!lk('price') && form.price.trim() === '') localErrors.value.price = '請輸入價格'
  if (needsNew.value) {
    if (form.name.trim() === '') localErrors.value.name = '請輸入名稱'
    if (form.asset_class === '') localErrors.value.asset_class = '請選擇類別'
  }
  if (Object.keys(localErrors.value).length) return
  const out: TradeLine = {
    ...props.line,
    account_id: form.account_id,
    symbol: form.symbol.trim(),
    quantity: form.quantity.trim(),
    price: form.price.trim(),
    fee: form.fee.trim() || '0',
    tax: form.tax.trim() || '0',
    note: form.note,
  }
  if (props.isKnown) {
    if (needsNew.value) {
      out.name = form.name.trim()
      out.asset_class = form.asset_class
    } else {
      delete out.name
      delete out.asset_class
    }
  }
  emit('submit', applyLocked(out, props.line, props.locked))
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <label class="field">
      <span class="lbl">帳戶</span>
      <select v-model="form.account_id" name="account_id" :disabled="lk('account_id')" :aria-invalid="!!err('account_id')">
        <option v-for="a in accountOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
      <span v-if="err('account_id')" class="err" role="alert">{{ err('account_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">代號</span>
      <input v-model="form.symbol" type="text" name="symbol" :disabled="lk('symbol')" :aria-invalid="!!err('symbol')" />
      <span v-if="err('symbol')" class="err" role="alert">{{ err('symbol') }}</span>
    </label>
    <template v-if="needsNew">
      <label class="field">
        <span class="lbl">名稱</span>
        <input v-model="form.name" type="text" name="name" :aria-invalid="!!err('name')" />
        <span v-if="err('name')" class="err" role="alert">{{ err('name') }}</span>
      </label>
      <label class="field">
        <span class="lbl">類別</span>
        <select v-model="form.asset_class" name="asset_class" :aria-invalid="!!err('asset_class')">
          <option value="" disabled>請選擇</option>
          <option value="equity">股票</option>
          <option value="bond">債券</option>
        </select>
        <span v-if="err('asset_class')" class="err" role="alert">{{ err('asset_class') }}</span>
      </label>
    </template>
    <label class="field">
      <span class="lbl">數量</span>
      <input v-model="form.quantity" type="text" inputmode="decimal" name="quantity" :disabled="lk('quantity')" :aria-invalid="!!err('quantity')" />
      <span v-if="err('quantity')" class="err" role="alert">{{ err('quantity') }}</span>
    </label>
    <label class="field">
      <span class="lbl">價格{{ cur }}</span>
      <input v-model="form.price" type="text" inputmode="decimal" name="price" :disabled="lk('price')" :aria-invalid="!!err('price')" />
      <span v-if="err('price')" class="err" role="alert">{{ err('price') }}</span>
    </label>
    <label class="field">
      <span class="lbl">手續費{{ cur }}</span>
      <input v-model="form.fee" type="text" inputmode="decimal" name="fee" :disabled="lk('fee')" :aria-invalid="!!err('fee')" />
      <span v-if="err('fee')" class="err" role="alert">{{ err('fee') }}</span>
    </label>
    <label class="field">
      <span class="lbl">稅{{ cur }}</span>
      <input v-model="form.tax" type="text" inputmode="decimal" name="tax" :disabled="lk('tax')" :aria-invalid="!!err('tax')" />
      <span v-if="err('tax')" class="err" role="alert">{{ err('tax') }}</span>
    </label>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="form.note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
    <FormActions :error="err('')" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
