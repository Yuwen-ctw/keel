<script lang="ts">
import type { Account } from '../../lib/catalog'
import type { TransferLine } from '../../lib/financeLines'

// 轉入帳戶的可選清單；只允許同幣別時，只列與轉出帳戶同幣別、且不是轉出帳戶的帳戶
export function transferToOptions(accounts: Account[], line: TransferLine, sameCurrency?: boolean): Account[] {
  const open = accounts.filter((a) => a.status !== 'closed' || a.id === line.to_account_id)
  if (!sameCurrency) return open
  const cur = accounts.find((a) => a.id === line.from_account_id)?.currency
  return open.filter((a) => a.currency === cur && a.id !== line.from_account_id)
}

// 同幣別限定時，轉入帳戶不在可選清單（轉出帳戶改變，或還原的帳戶已關閉）就換成第一個可選的帳戶
export function normalizeTransferTo(accounts: Account[], line: TransferLine, sameCurrency?: boolean): TransferLine {
  if (!sameCurrency) return line
  const opts = transferToOptions(accounts, line, true)
  if (opts.some((a) => a.id === line.to_account_id)) return line
  return { ...line, to_account_id: opts[0]?.id ?? '' }
}
</script>

<script setup lang="ts">
import { computed } from 'vue'
import { catalogList, useCatalog } from '../../lib/catalog'
import { accountCurrencyOf, isLocked, transferCrossCurrency } from '../../lib/financeLines'
import { catalogCtx } from '../../lib/items/ctx'
import { transferDef } from '../../lib/items/finance'
import ItemField from '../ItemField.vue'
import { useFieldModel, useOriginal } from './useFieldModel'

// 受控欄位區：目錄預設取自 useCatalog；外框表單可傳入同名 props 覆寫
const props = defineProps<{
  modelValue: TransferLine
  errors?: Record<string, string>
  locked?: string[]
  disabled?: boolean
  original?: Partial<TransferLine>
  accounts?: Account[]
  // 只允許同幣別轉移：轉入選單只列與轉出帳戶同幣別、且不是轉出帳戶的帳戶（手動新增用）
  sameCurrency?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [TransferLine] }>()

// 目錄來源只在 setup 決定一次：這幾個目錄 props 不可在 undefined 與有值之間切換
const catalog = props.accounts ? null : useCatalog()
const accounts = computed(() => props.accounts ?? catalog?.accounts.data.value ?? [])

const { set, bind } = useFieldModel(props, (x) => emit('update:modelValue', x))
const amountFrom = bind('amount_from')
const amountTo = bind('amount_to')
const fxRate = bind('fx_rate', (r) => r ?? '')
const note = bind('note')

const lk = (name: string) => isLocked(props.locked, name) || !!props.disabled
const err = (name: string) => props.errors?.[name]

// 原值比對：帳戶名稱與金額幣別依帳戶清單（外框傳入的清單視為已載入）
const ctx = computed(() => catalogCtx({ accounts: props.accounts ?? (catalog ? catalogList(catalog.accounts) : null) }))
const { mark, restore } = useOriginal({
  value: () => props.modelValue,
  original: () => props.original,
  set,
  def: () => transferDef,
  ctx: () => ctx.value,
})

const currencyOf = (id: string) => accounts.value.find((a) => a.id === id)?.currency
const isCross = (l: TransferLine) => transferCrossCurrency(l, accountCurrencyOf(accounts.value))
// 帳戶改變時一併處理連動：同幣別限定下轉入帳戶不可選就換成第一個可選的；由同幣別改為跨幣別時清掉沿用的轉入金額與匯率
function pickAccount(key: 'from_account_id' | 'to_account_id', id: string) {
  const before = props.modelValue
  let next: TransferLine = { ...before, [key]: id }
  if (key === 'from_account_id') next = normalizeTransferTo(accounts.value, next, props.sameCurrency)
  if (!isCross(before) && isCross(next)) next = { ...next, amount_to: '', fx_rate: '' }
  emit('update:modelValue', next)
}
const fromId = computed({ get: () => props.modelValue.from_account_id, set: (id: string) => pickAccount('from_account_id', id) })
const toId = computed({ get: () => props.modelValue.to_account_id, set: (id: string) => pickAccount('to_account_id', id) })

const fromOptions = computed(() => {
  if (!props.sameCurrency) return accounts.value.filter((a) => a.status !== 'closed' || a.id === fromId.value)
  // 同幣別限定時只列有同幣別夥伴的帳戶，避免選了之後轉入選單是空的
  const open = accounts.value.filter((a) => a.status !== 'closed')
  return open.filter((a) => open.some((b) => b.id !== a.id && b.currency === a.currency))
})
const toOptions = computed(() => transferToOptions(accounts.value, props.modelValue, props.sameCurrency))
const fromCurrency = computed(() => currencyOf(fromId.value))
const toCurrency = computed(() => currencyOf(toId.value))
const crossCurrency = computed(() => isCross(props.modelValue))
// 顯示在欄位下的錯誤鍵（依目前顯示的欄位）：其餘錯誤由彈窗顯示在表單上方
defineExpose({
  errorKeys: computed(() => ['from_account_id', 'to_account_id', 'amount_from', 'note', ...(crossCurrency.value ? ['amount_to', 'fx_rate'] : [])]),
})
</script>

<template>
  <div class="form">
    <ItemField class="field" label="轉出帳戶" :error="err('from_account_id')" :original="mark('from_account_id')" :disabled="lk('from_account_id')" @restore="restore('from_account_id')">
      <select v-model="fromId" name="from_account_id" :disabled="lk('from_account_id')" :aria-invalid="!!err('from_account_id')">
        <option v-for="a in fromOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
    </ItemField>
    <ItemField class="field" label="轉入帳戶" :error="err('to_account_id')" :original="mark('to_account_id')" :disabled="lk('to_account_id')" @restore="restore('to_account_id')">
      <select v-model="toId" name="to_account_id" :disabled="lk('to_account_id')" :aria-invalid="!!err('to_account_id')">
        <option v-for="a in toOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
    </ItemField>
    <ItemField
      class="field"
      :label="`轉出金額${fromCurrency ? `（${fromCurrency}）` : ''}`"
      :error="err('amount_from')"
      :original="mark('amount_from')"
      :disabled="lk('amount_from')"
      @restore="restore('amount_from')"
    >
      <input v-model="amountFrom" type="text" inputmode="decimal" name="amount_from" :disabled="lk('amount_from')" :aria-invalid="!!err('amount_from')" />
    </ItemField>
    <template v-if="crossCurrency">
      <ItemField
        class="field"
        :label="`轉入金額（${toCurrency}）`"
        :error="err('amount_to')"
        :original="mark('amount_to')"
        :disabled="lk('amount_to')"
        @restore="restore('amount_to')"
      >
        <input v-model="amountTo" type="text" inputmode="decimal" name="amount_to" :disabled="lk('amount_to')" :aria-invalid="!!err('amount_to')" />
      </ItemField>
      <ItemField class="field" label="匯率" :error="err('fx_rate')" :original="mark('fx_rate')" :disabled="lk('fx_rate')" @restore="restore('fx_rate')">
        <input v-model="fxRate" type="text" inputmode="decimal" name="fx_rate" :disabled="lk('fx_rate')" :aria-invalid="!!err('fx_rate')" />
      </ItemField>
    </template>
    <ItemField class="field" label="備註" :error="err('note')" :original="mark('note')" :disabled="lk('note')" @restore="restore('note')">
      <input v-model="note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
    </ItemField>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
