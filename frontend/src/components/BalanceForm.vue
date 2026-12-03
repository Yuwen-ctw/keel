<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import FormActions from './FormActions.vue'
import { applyLocked, isLocked } from '../lib/financeLines'
import type { Account } from '../lib/catalog'
import type { BalanceLine } from '../lib/financeLines'

const props = defineProps<{
  line: BalanceLine
  accounts: Account[]
  saving?: boolean
  errors?: Record<string, string>
  locked?: string[]
}>()
const emit = defineEmits<{
  submit: [line: BalanceLine]
  cancel: []
}>()

const form = reactive({
  account_id: props.line.account_id,
  amount: props.line.amount,
  delta: props.line.delta ?? '',
})
const mode = ref<'amount' | 'delta'>(props.line.delta != null ? 'delta' : 'amount')
const localErrors = ref<Record<string, string>>({})

const accountOptions = computed(() =>
  props.accounts.filter((a) => a.status !== 'closed' || a.id === form.account_id),
)
const account = computed(() => props.accounts.find((a) => a.id === form.account_id))
const currency = computed(() => account.value?.currency ?? null)

const lk = (name: string) => isLocked(props.locked, name)

// 增減只限現金帳戶；修改提案鎖定 delta 時只改金額，delta 維持原值
const canDelta = computed(() => account.value?.type === 'cash' && !lk('delta'))
const deltaMode = computed(() => mode.value === 'delta' && canDelta.value)

// 換成非現金帳戶時回到設定餘額
watch(canDelta, (ok) => {
  if (!ok && mode.value === 'delta' && !lk('delta')) setMode('amount')
})

function setMode(m: 'amount' | 'delta') {
  mode.value = m
  if (m === 'amount') form.delta = ''
  else form.amount = ''
}

function err(name: string): string | undefined {
  return localErrors.value[name] ?? props.errors?.[name]
}

function submit() {
  localErrors.value = {}
  if (deltaMode.value) {
    if (form.delta.trim() === '') localErrors.value.delta = '請輸入增減金額'
  } else if (!lk('amount') && form.amount.trim() === '') localErrors.value.amount = '請輸入金額'
  if (Object.keys(localErrors.value).length) return
  const out: BalanceLine = { ...props.line, account_id: form.account_id }
  // 唯讀欄位由後端計算，不送出
  delete out.before
  delete out.prev_amount
  delete out.balance_on
  if (deltaMode.value) {
    out.delta = form.delta.trim()
    delete (out as Partial<BalanceLine>).amount
  } else {
    out.amount = form.amount.trim()
    delete out.delta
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
    <div v-if="canDelta" class="field">
      <div class="seg" role="group">
        <button type="button" :class="{ on: !deltaMode }" :aria-pressed="!deltaMode" @click="setMode('amount')">設定餘額</button>
        <button type="button" :class="{ on: deltaMode }" :aria-pressed="deltaMode" @click="setMode('delta')">增減</button>
      </div>
    </div>
    <label v-if="deltaMode" class="field">
      <span class="lbl">增減{{ currency ? `（${currency}）` : '' }}</span>
      <input v-model="form.delta" type="text" inputmode="decimal" name="delta" :aria-invalid="!!err('delta')" />
      <span v-if="err('delta')" class="err" role="alert">{{ err('delta') }}</span>
    </label>
    <label v-else class="field">
      <span class="lbl">金額{{ currency ? `（${currency}）` : '' }}</span>
      <input
        v-model="form.amount"
        type="text"
        inputmode="decimal"
        name="amount"
        :disabled="lk('amount')"
        :aria-invalid="!!err('amount')"
      />
      <span v-if="err('amount')" class="err" role="alert">{{ err('amount') }}</span>
    </label>
    <FormActions :error="err('')" :saving="saving" @cancel="emit('cancel')">
      <template #extra><slot name="extra" /></template>
    </FormActions>
  </form>
</template>

<style scoped src="./lineForm.css"></style>
