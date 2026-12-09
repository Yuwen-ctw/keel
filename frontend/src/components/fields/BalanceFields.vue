<script setup lang="ts">
import { computed, watch } from 'vue'
import { catalogList, useCatalog, type Account } from '../../lib/catalog'
import { balanceCanDelta, balanceDeltaMode, isLocked, type BalanceLine } from '../../lib/financeLines'
import { catalogCtx } from '../../lib/items/ctx'
import { balanceDef } from '../../lib/items/finance'
import ItemField from '../ItemField.vue'
import { useFieldModel, useOriginal } from './useFieldModel'

// 受控欄位區：目錄預設取自 useCatalog；外框表單可傳入同名 props 覆寫
const props = defineProps<{
  modelValue: BalanceLine
  errors?: Record<string, string>
  locked?: string[]
  disabled?: boolean
  original?: Partial<BalanceLine>
  accounts?: Account[]
}>()
const emit = defineEmits<{ 'update:modelValue': [BalanceLine] }>()

// 目錄來源只在 setup 決定一次：這幾個目錄 props 不可在 undefined 與有值之間切換
const catalog = props.accounts ? null : useCatalog()
const accounts = computed(() => props.accounts ?? catalog?.accounts.data.value ?? [])

const { set, bind } = useFieldModel(props, (x) => emit('update:modelValue', x))
const accountId = bind('account_id')
const amount = bind('amount')
const delta = bind('delta', (d) => d ?? '')

const lockedDelta = computed(() => isLocked(props.locked, 'delta'))
const lk = (name: string) => isLocked(props.locked, name) || !!props.disabled
const err = (name: string) => props.errors?.[name]

// 原值比對：帳戶名稱與金額幣別依帳戶清單（外框傳入的清單視為已載入）
const ctx = computed(() => catalogCtx({ accounts: props.accounts ?? (catalog ? catalogList(catalog.accounts) : null) }))
const { mark, restore } = useOriginal({
  value: () => props.modelValue,
  original: () => props.original,
  set,
  def: () => balanceDef,
  ctx: () => ctx.value,
})

const accountOptions = computed(() => accounts.value.filter((a) => a.status !== 'closed' || a.id === accountId.value))
const account = computed(() => accounts.value.find((a) => a.id === accountId.value))
const currency = computed(() => account.value?.currency ?? null)
const cur = computed(() => (currency.value ? `（${currency.value}）` : ''))

// 增減只限現金帳戶；修改提案鎖定 delta 時只改金額，delta 維持原值。有 delta 值即為增減模式
const canDelta = computed(() => balanceCanDelta(account.value?.type, lockedDelta.value))
const deltaMode = computed(() => balanceDeltaMode(props.modelValue, canDelta.value))

// 原值的方式（設定餘額或增減）：原值有 delta 為增減，只有 amount 為設定餘額
const originalMode = computed<'amount' | 'delta' | null>(() => {
  const o = props.original
  if (!o) return null
  if (o.delta != null) return 'delta'
  return 'amount' in o ? 'amount' : null
})
const modeChanged = computed(() => !!originalMode.value && originalMode.value !== (deltaMode.value ? 'delta' : 'amount'))
// 方式與原值不同時，顯示中的欄位以「方式」比對（原本：設定餘額 900／增減 -100），還原回到原本的方式與數值
const modePatch = (): Partial<BalanceLine> =>
  originalMode.value === 'delta'
    ? { delta: props.original!.delta, amount: props.original!.amount ?? props.modelValue.amount }
    : { delta: undefined, amount: props.original!.amount ?? props.modelValue.amount }
const valueMark = (key: 'amount' | 'delta') => (modeChanged.value ? mark('mode', modePatch()) : mark(key))
function restoreValue(key: 'amount' | 'delta') {
  if (!modeChanged.value) return restore(key)
  const next: BalanceLine = { ...props.modelValue, ...modePatch() }
  if (next.delta === undefined) delete next.delta
  emit('update:modelValue', next)
}

// 換成非現金帳戶時回到設定餘額（只清增減，保留金額）
watch(canDelta, (ok) => {
  if (!ok && props.modelValue.delta != null && !lockedDelta.value) toAmountMode()
})

function toAmountMode() {
  const next: BalanceLine = { ...props.modelValue }
  delete next.delta
  emit('update:modelValue', next)
}

// 切換模式只清掉另一個模式的欄位；點選目前的模式不做事
function setMode(m: 'amount' | 'delta') {
  if (m === (deltaMode.value ? 'delta' : 'amount')) return
  if (m === 'amount') toAmountMode()
  else emit('update:modelValue', { ...props.modelValue, delta: '', amount: '' })
}
// 顯示在欄位下的錯誤鍵（依目前顯示的欄位）：其餘錯誤由彈窗顯示在表單上方
defineExpose({ errorKeys: computed(() => ['account_id', deltaMode.value ? 'delta' : 'amount']) })
</script>

<template>
  <div class="form">
    <ItemField class="field" label="帳戶" :error="err('account_id')" :original="mark('account_id')" :disabled="lk('account_id')" @restore="restore('account_id')">
      <select v-model="accountId" name="account_id" :disabled="lk('account_id')" :aria-invalid="!!err('account_id')">
        <option v-for="a in accountOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
    </ItemField>
    <div v-if="canDelta" class="field">
      <div class="seg" role="group">
        <button type="button" :class="{ on: !deltaMode }" :aria-pressed="!deltaMode" :disabled="disabled" @click="setMode('amount')">設定餘額</button>
        <button type="button" :class="{ on: deltaMode }" :aria-pressed="deltaMode" :disabled="disabled" @click="setMode('delta')">增減</button>
      </div>
    </div>
    <ItemField v-if="deltaMode" class="field" :label="`增減${cur}`" :error="err('delta')" :original="valueMark('delta')" :disabled="disabled" @restore="restoreValue('delta')">
      <input v-model="delta" type="text" inputmode="decimal" name="delta" :disabled="disabled" :aria-invalid="!!err('delta')" />
    </ItemField>
    <ItemField v-else class="field" :label="`金額${cur}`" :error="err('amount')" :original="valueMark('amount')" :disabled="lk('amount')" @restore="restoreValue('amount')">
      <input v-model="amount" type="text" inputmode="decimal" name="amount" :disabled="lk('amount')" :aria-invalid="!!err('amount')" />
    </ItemField>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
