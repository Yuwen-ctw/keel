<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import Button from './Button.vue'
import type { Account } from '../lib/catalog'
import type { TradeLine } from '../lib/financeLines'

const props = defineProps<{
  line: TradeLine
  accounts: Account[]
  saving?: boolean
  errors?: Record<string, string>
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
})
const localErrors = ref<Record<string, string>>({})

const accountOptions = computed(() =>
  props.accounts.filter((a) => a.type === 'brokerage' && (a.status !== 'closed' || a.id === form.account_id)),
)

function err(name: string): string | undefined {
  return localErrors.value[name] ?? props.errors?.[name]
}

function submit() {
  localErrors.value = {}
  if (form.quantity.trim() === '') localErrors.value.quantity = '請輸入數量'
  if (form.price.trim() === '') localErrors.value.price = '請輸入價格'
  if (Object.keys(localErrors.value).length) return
  emit('submit', {
    ...props.line,
    account_id: form.account_id,
    symbol: form.symbol.trim(),
    quantity: form.quantity.trim(),
    price: form.price.trim(),
    fee: form.fee.trim() || '0',
    tax: form.tax.trim() || '0',
    note: form.note,
  })
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <label class="field">
      <span class="lbl">帳戶</span>
      <select v-model="form.account_id" name="account_id" :aria-invalid="!!err('account_id')">
        <option v-for="a in accountOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
      <span v-if="err('account_id')" class="err" role="alert">{{ err('account_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">代號</span>
      <input v-model="form.symbol" type="text" name="symbol" :aria-invalid="!!err('symbol')" />
      <span v-if="err('symbol')" class="err" role="alert">{{ err('symbol') }}</span>
    </label>
    <label class="field">
      <span class="lbl">數量</span>
      <input v-model="form.quantity" type="text" inputmode="decimal" name="quantity" :aria-invalid="!!err('quantity')" />
      <span v-if="err('quantity')" class="err" role="alert">{{ err('quantity') }}</span>
    </label>
    <label class="field">
      <span class="lbl">價格</span>
      <input v-model="form.price" type="text" inputmode="decimal" name="price" :aria-invalid="!!err('price')" />
      <span v-if="err('price')" class="err" role="alert">{{ err('price') }}</span>
    </label>
    <label class="field">
      <span class="lbl">手續費</span>
      <input v-model="form.fee" type="text" inputmode="decimal" name="fee" :aria-invalid="!!err('fee')" />
      <span v-if="err('fee')" class="err" role="alert">{{ err('fee') }}</span>
    </label>
    <label class="field">
      <span class="lbl">稅</span>
      <input v-model="form.tax" type="text" inputmode="decimal" name="tax" :aria-invalid="!!err('tax')" />
      <span v-if="err('tax')" class="err" role="alert">{{ err('tax') }}</span>
    </label>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="form.note" type="text" name="note" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
    <p v-if="err('')" class="err" role="alert">{{ err('') }}</p>
    <div class="actions">
      <Button variant="secondary" @click="emit('cancel')">取消</Button>
      <Button type="submit" :disabled="saving">儲存</Button>
    </div>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
