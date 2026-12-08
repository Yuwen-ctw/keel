<script setup lang="ts">
import { computed, watch } from 'vue'
import { useCatalog, type Account } from '../../lib/catalog'
import { balanceCanDelta, balanceDeltaMode, isLocked, type BalanceLine } from '../../lib/financeLines'
import { useFieldModel } from './useFieldModel'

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

const { bind } = useFieldModel(props, (x) => emit('update:modelValue', x))
const accountId = bind('account_id')
const amount = bind('amount')
const delta = bind('delta', (d) => d ?? '')

const lockedDelta = computed(() => isLocked(props.locked, 'delta'))
const lk = (name: string) => isLocked(props.locked, name) || !!props.disabled
const err = (name: string) => props.errors?.[name]

const accountOptions = computed(() => accounts.value.filter((a) => a.status !== 'closed' || a.id === accountId.value))
const account = computed(() => accounts.value.find((a) => a.id === accountId.value))
const currency = computed(() => account.value?.currency ?? null)

// 增減只限現金帳戶；修改提案鎖定 delta 時只改金額，delta 維持原值。有 delta 值即為增減模式
const canDelta = computed(() => balanceCanDelta(account.value?.type, lockedDelta.value))
const deltaMode = computed(() => balanceDeltaMode(props.modelValue, canDelta.value))

// 換成非現金帳戶時回到設定餘額
watch(canDelta, (ok) => {
  if (!ok && props.modelValue.delta != null && !lockedDelta.value) setMode('amount')
})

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
    <div v-if="canDelta" class="field">
      <div class="seg" role="group">
        <button type="button" :class="{ on: !deltaMode }" :aria-pressed="!deltaMode" :disabled="disabled" @click="setMode('amount')">設定餘額</button>
        <button type="button" :class="{ on: deltaMode }" :aria-pressed="deltaMode" :disabled="disabled" @click="setMode('delta')">增減</button>
      </div>
    </div>
    <label v-if="deltaMode" class="field">
      <span class="lbl">增減{{ currency ? `（${currency}）` : '' }}</span>
      <input v-model="delta" type="text" inputmode="decimal" name="delta" :disabled="disabled" :aria-invalid="!!err('delta')" />
      <span v-if="err('delta')" class="err" role="alert">{{ err('delta') }}</span>
    </label>
    <label v-else class="field">
      <span class="lbl">金額{{ currency ? `（${currency}）` : '' }}</span>
      <input v-model="amount" type="text" inputmode="decimal" name="amount" :disabled="lk('amount')" :aria-invalid="!!err('amount')" />
      <span v-if="err('amount')" class="err" role="alert">{{ err('amount') }}</span>
    </label>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
