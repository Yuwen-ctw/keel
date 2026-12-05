<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import FormActions from './FormActions.vue'
import { todayTaipei } from '../lib/dates'
import { useFormErrors } from '../lib/formErrors'
import { STALE_MESSAGE, type useManualCreate } from '../lib/manualCreate'
import { formatMoney, isZeroMoney, negateMoney, sumMoney, type Currency } from '../lib/money'
import { showError, showNotice } from '../lib/notice'

// 送出失敗且結果不明時，重開面板還原的內容
export interface BalanceDraft {
  mode: 'delta' | 'amount'
  direction: 'decrease' | 'increase'
  input: string
  note: string
}

// manual 由頁面持有：面板在儲存中被關閉、表單卸載後，請求仍照常完成，成功後的關閉、重新載入與提示由 manual 的 onSaved 處理
const props = defineProps<{
  manual: ReturnType<typeof useManualCreate<BalanceDraft>>
  accountId: string
  type: string
  currency: Currency
  balance: string | null
}>()
const emit = defineEmits<{ cancel: [] }>()

const canDelta = computed(() => props.type === 'cash')
const draft = props.manual.restore.value
const mode = ref<'delta' | 'amount'>(draft?.mode ?? (canDelta.value ? 'delta' : 'amount'))
const direction = ref<'decrease' | 'increase'>(draft?.direction ?? 'decrease')
// 設定餘額預填目前餘額；現金帳戶預設增減，金額留空
const input = ref(draft?.input ?? (!canDelta.value && props.balance !== null ? props.balance : ''))
const note = ref(draft?.note ?? '')
const localError = ref('')

const form = useFormErrors(['balances[0].delta', 'balances[0].amount'])
const saving = computed(() => props.manual.busy.value)
let unmounted = false
onBeforeUnmount(() => {
  unmounted = true
})

function setMode(m: 'delta' | 'amount') {
  if (mode.value === m) return
  mode.value = m
  input.value = m === 'amount' ? (props.balance ?? '') : ''
  localError.value = ''
}

// 去除千分位（只接受正確的三位分組）與空白，正規化為去掉前導 0 的字串；不合法回傳 null
const cleaned = computed<string | null>(() => {
  let s = input.value.replace(/\s/g, '')
  if (s.includes(',')) {
    if (!/^-?\d{1,3}(,\d{3})+(\.\d+)?$/.test(s)) return null
    s = s.replace(/,/g, '')
  }
  const re = mode.value === 'amount' ? /^(-?)(\d+)(\.\d{1,4})?$/ : /^()(\d+)(\.\d{1,4})?$/
  const m = re.exec(s)
  if (!m) return null
  const int = m[2].replace(/^0+(?=\d)/, '')
  const frac = m[3] ?? ''
  const zero = int === '0' && /^\.?0*$/.test(frac)
  return (m[1] && !zero ? '-' : '') + int + frac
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
  form.clear()
  try {
    const outcome = await props.manual.submit(
      { kind: 'general', occurred_on: todayTaipei(), note: note.value.trim(), payload: { finance: { balances: [line] } } },
      { mode: mode.value, direction: direction.value, input: input.value, note: note.value },
    )
    // 已儲存較早的不同內容：提示晚於頁面的成功處理，不被「已更新」取代
    if (outcome === 'stale') showNotice(STALE_MESSAGE)
  } catch (e) {
    // 儲存中關閉面板後表單已卸載，錯誤無處顯示，改用通知
    if (unmounted) showError(e)
    else form.fail(e)
  }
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
