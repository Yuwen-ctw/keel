<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { ApiError } from '../lib/api'
import { AmendmentAlreadyApplied, useAmendmentCommit } from '../lib/amendments'
import { AMEND_LOCKED, amendSet } from '../lib/amendmentEdit'
import { useCatalog } from '../lib/catalog'
import type { BalanceLine } from '../lib/financeLines'
import { formatMoney, type Currency } from '../lib/money'
import { errorMessage, showNotice } from '../lib/notice'
import { SOURCES } from '../lib/sourceLabels'
import BalanceForm from './BalanceForm.vue'
import Button from './Button.vue'
import Sheet from './Sheet.vue'

// 已入帳的餘額快照（帳戶明細的一筆）；只有金額可以修改
// refresh：表單已關閉（儲存途中被關掉）後確認才成功時呼叫，讓頁面重新載入；此時元件已卸載，事件送不出去
const props = defineProps<{
  snapshot: { id: string; date: string; amount: string; account_id: string; source: string }
  accountName: string
  currency: string
  refresh?: () => void
}>()
const emit = defineEmits<{ saved: []; cancel: [] }>()

const catalog = useCatalog()
const amendment = useAmendmentCommit()
// 表單關閉（取消、點背景、換一筆）時，捨棄確認失敗而保留的草稿
let closed = false
onBeforeUnmount(() => {
  closed = true
  void amendment.abandon().catch(() => {})
})
function done() {
  if (closed) props.refresh?.()
  else emit('saved')
}

const saving = ref(false)
const errors = ref<Record<string, string>>({})

const line: BalanceLine = { account_id: props.snapshot.account_id, amount: props.snapshot.amount }
const money = (s: string) => formatMoney(s, { currency: props.currency as Currency })

const FIELD = /^amendments\[0\]\.set\.(\w+)/
function fail(e: unknown) {
  if (e instanceof ApiError) {
    const m = FIELD.exec(e.field ?? '')
    errors.value = m ? { [m[1]]: e.message } : { '': e.message }
  } else {
    errors.value = { '': errorMessage(e) }
  }
}

async function run(payload: unknown): Promise<boolean> {
  saving.value = true
  errors.value = {}
  try {
    await amendment.commit('amendment', payload)
    return true
  } catch (e) {
    if (e instanceof AmendmentAlreadyApplied) {
      // 上一次的修改其實已生效：關閉並重新載入，讓使用者看到目前的值再決定是否修改
      showNotice(e.message)
      done()
      return false
    }
    fail(e)
    return false
  } finally {
    saving.value = false
  }
}

async function submit(next: BalanceLine) {
  if (saving.value) return
  const set = amendSet('balance_snapshot', next, line)
  if (Object.keys(set).length === 0) {
    // 沒有變更：只關閉，不重新載入列表（卸載時會捨棄保留的草稿）
    emit('cancel')
    return
  }
  const payload = { finance: { amendments: [{ target: 'balance_snapshot', target_id: props.snapshot.id, action: 'update', set }] } }
  if (await run(payload)) done()
}

const confirmVoid = ref(false)
async function voidLine() {
  if (saving.value) return
  const payload = { finance: { amendments: [{ target: 'balance_snapshot', target_id: props.snapshot.id, action: 'void' }] } }
  const ok = await run(payload)
  confirmVoid.value = false
  if (ok) done()
}
</script>

<template>
  <div class="posted">
    <p class="meta">
      <span>{{ snapshot.date }}</span>
      <span>來源：{{ SOURCES[snapshot.source] ?? snapshot.source }}</span>
    </p>
    <BalanceForm
      :line="line"
      :accounts="catalog.accounts.data.value ?? []"
      :saving="saving"
      :errors="errors"
      :locked="AMEND_LOCKED.balance_snapshot"
      @submit="submit"
      @cancel="emit('cancel')"
    >
      <template #extra>
        <Button variant="secondary" :disabled="saving" @click="confirmVoid = true">作廢</Button>
      </template>
    </BalanceForm>
    <Sheet v-model="confirmVoid" title="作廢餘額">
      <p class="confirm-text">
        確定要作廢這筆餘額紀錄？<br />
        {{ snapshot.date }} · {{ accountName }} · {{ money(snapshot.amount) }}
      </p>
      <div class="actions">
        <Button variant="secondary" @click="confirmVoid = false">取消</Button>
        <Button :disabled="saving" @click="voidLine">確認作廢</Button>
      </div>
    </Sheet>
  </div>
</template>

<style scoped>
.posted {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.meta {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.confirm-text {
  margin: 0 0 16px;
  line-height: 1.6;
}
.actions {
  display: flex;
  gap: 10px;
  justify-content: flex-end;
}
</style>
