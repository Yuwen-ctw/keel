<script setup lang="ts">
import { computed, ref } from 'vue'
import FormActions from './FormActions.vue'
import { todayTaipei } from '../lib/dates'
import { useFormErrors } from '../lib/formErrors'
import { STALE_MESSAGE, useManualCreate, type ManualOutcome } from '../lib/manualCreate'
import { formatMoney, isZeroMoney, negateMoney, sumMoney, type Currency } from '../lib/money'
import { showNotice } from '../lib/notice'

const props = defineProps<{
  accountId: string
  type: string
  currency: Currency
  balance: string | null
}>()
const emit = defineEmits<{
  saved: [outcome: ManualOutcome]
  cancel: []
}>()

const canDelta = computed(() => props.type === 'cash')
const mode = ref<'delta' | 'amount'>(canDelta.value ? 'delta' : 'amount')
const direction = ref<'decrease' | 'increase'>('decrease')
// 非現金帳戶直接預填目前餘額；現金帳戶預設增減，金額留空
const input = ref(!canDelta.value && props.balance !== null ? props.balance : '')
const note = ref('')
const localError = ref('')

const manual = useManualCreate<null>()
const form = useFormErrors(['balances[0].delta', 'balances[0].amount'])
const saving = computed(() => manual.busy.value || form.busy.value)

function setMode(m: 'delta' | 'amount') {
  if (mode.value === m) return
  mode.value = m
  input.value = ''
  localError.value = ''
}

// 去除千分位與空白；不合法回傳 null
const cleaned = computed<string | null>(() => {
  const s = input.value.replace(/[,\s]/g, '')
  const re = mode.value === 'amount' ? /^-?\d+(\.\d{1,4})?$/ : /^\d+(\.\d{1,4})?$/
  return re.test(s) ? s : null
})

const preview = computed(() => {
  const v = cleaned.value
  if (v === null) return null
  const before = props.balance ?? '0'
  let after: string
  let diff: string
  if (mode.value === 'delta') {
    diff = direction.value === 'decrease' ? negateMoney(v) : v
    after = sumMoney([before, diff])
  } else {
    after = v
    diff = sumMoney([v, negateMoney(before)])
  }
  const cur = props.currency
  return {
    text: `${props.balance === null ? '無' : formatMoney(props.balance, { currency: cur })} → ${formatMoney(after, { currency: cur })}（${formatMoney(diff, { sign: true, currency: cur })}）`,
    negative: after.startsWith('-'),
  }
})

// 兩個欄位的後端錯誤都顯示在目前模式的金額欄位下方
const amountError = computed(
  () => localError.value || form.errors['balances[0].delta'] || form.errors['balances[0].amount'] || '',
)

async function submit() {
  if (saving.value) return
  localError.value = ''
  const v = cleaned.value
  if (input.value.trim() === '') {
    localError.value = mode.value === 'delta' ? '請輸入增減金額' : '請輸入金額'
    return
  }
  if (v === null || (mode.value === 'delta' && isZeroMoney(v))) {
    localError.value = mode.value === 'delta' ? '增減金額須大於 0' : '金額格式不正確'
    return
  }
  const line =
    mode.value === 'delta'
      ? { account_id: props.accountId, delta: direction.value === 'decrease' ? negateMoney(v) : v }
      : { account_id: props.accountId, amount: v }
  let outcome: ManualOutcome | null = null
  const ok = await form.run(async () => {
    outcome = await manual.submit(
      { kind: 'general', occurred_on: todayTaipei(), note: note.value.trim(), payload: { finance: { balances: [line] } } },
      null,
    )
  })
  if (!ok || outcome === null) return
  if (outcome === 'stale') showNotice(STALE_MESSAGE)
  emit('saved', outcome)
}
</script>

<template>
  <form class="form" novalidate @submit.prevent="submit">
    <div v-if="canDelta" class="field">
      <div class="seg" role="group" aria-label="更新方式">
        <button type="button" :class="{ on: mode === 'delta' }" :aria-pressed="mode === 'delta'" :disabled="saving" @click="setMode('delta')">增減</button>
        <button type="button" :class="{ on: mode === 'amount' }" :aria-pressed="mode === 'amount'" :disabled="saving" @click="setMode('amount')">設定餘額</button>
      </div>
    </div>
    <div v-if="mode === 'delta'" class="field">
      <div class="seg" role="group" aria-label="增減方向">
        <button type="button" :class="{ on: direction === 'decrease' }" :aria-pressed="direction === 'decrease'" :disabled="saving" @click="direction = 'decrease'">減少</button>
        <button type="button" :class="{ on: direction === 'increase' }" :aria-pressed="direction === 'increase'" :disabled="saving" @click="direction = 'increase'">增加</button>
      </div>
    </div>
    <label class="field">
      <span class="lbl">{{ mode === 'delta' ? '金額' : '新餘額' }}</span>
      <input
        v-model="input"
        type="text"
        inputmode="decimal"
        :name="mode === 'delta' ? 'delta' : 'amount'"
        :disabled="saving"
        :aria-invalid="!!amountError"
      />
      <span v-if="amountError" class="err" role="alert">{{ amountError }}</span>
      <span v-if="preview" class="preview" :class="{ neg: preview.negative }" data-testid="ub-preview">{{ preview.text }}</span>
    </label>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="note" type="text" name="note" :disabled="saving" />
    </label>
    <FormActions :error="form.general.value" :saving="saving" @cancel="emit('cancel')" />
  </form>
</template>

<style scoped src="./lineForm.css"></style>
<style scoped>
.preview {
  font-size: var(--fs-md);
  font-variant-numeric: tabular-nums;
  color: var(--text-muted);
}
.preview.neg {
  color: var(--danger);
}
.seg button:disabled {
  opacity: 0.6;
}
</style>
