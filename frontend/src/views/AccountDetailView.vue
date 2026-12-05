<script setup lang="ts">
import { computed, nextTick, shallowRef, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, ApiError } from '../lib/api'
import { useCatalog } from '../lib/catalog'
import { formatDateY, todayTaipei } from '../lib/dates'
import { useManualCreate } from '../lib/manualCreate'
import { formatMoney, type Currency } from '../lib/money'
import { goBackOr } from '../lib/overviewNav'
import { showError, showNotice } from '../lib/notice'
import { SOURCES } from '../lib/sourceLabels'
import Button from '../components/Button.vue'
import Card from '../components/Card.vue'
import Icon from '../components/Icon.vue'
import PostedBalanceLine from '../components/PostedBalanceLine.vue'
import Sheet from '../components/Sheet.vue'
import UpdateBalanceForm, { type BalanceDraft } from '../components/UpdateBalanceForm.vue'

interface Account {
  id: string
  name: string
  type: string
  currency: Currency
  balance: string | null
  as_of: string | null
}
interface Snapshot {
  id: string
  event_id: string
  date: string
  amount: string
  delta: string | null
  change: string | null
  source: string
  note: string
  expense: { merchant: string; item: string; occurred_on: string } | null
}
interface Transfer {
  id: string
  event_id: string
  date: string
  amount: string
  counterparty_name: string
  note: string
}

const LIMIT = 50
const route = useRoute()
const router = useRouter()
const today = todayTaipei()
const accountId = computed(() => String(route.params.id))

const account = ref<Account | null>(null)
const snapshots = ref<Snapshot[]>([])
const next = ref('')
const loading = ref(false)
const loaded = ref(false)
const failed = ref(false)
const notFound = ref(false)
let seq = 0
let tSeq = 0

const transfers = ref<Transfer[]>([])
const transfersNext = ref('')
const transfersLoading = ref(false)

const cur = computed(() => account.value?.currency)
// 帳戶模式的證券帳戶才有快照，所以回得到快照的證券帳戶就有轉移
const hasTransfers = computed(() => account.value?.type === 'brokerage')

const base = () => `/v1/accounts/${encodeURIComponent(accountId.value)}`

async function load(more = false): Promise<void> {
  if (more && (loading.value || !next.value)) return
  const mine = ++seq
  loading.value = true
  try {
    const q = `limit=${LIMIT}${more ? `&before=${encodeURIComponent(next.value)}` : ''}`
    const res = await api<{ account: Account; snapshots: Snapshot[]; next: string | null }>('GET', `${base()}/snapshots?${q}`)
    if (mine !== seq) return
    account.value = res.account
    snapshots.value = more
      ? [...snapshots.value, ...res.snapshots.filter((x) => !snapshots.value.some((y) => y.id === x.id))]
      : res.snapshots
    next.value = res.next ?? ''
    loaded.value = true
    failed.value = false
    notFound.value = false
    if (!more && res.account.type === 'brokerage') void loadTransfers()
    void recheck()
  } catch (e) {
    if (mine !== seq) return
    if (e instanceof ApiError && e.status === 404) {
      notFound.value = true
    } else {
      failed.value = true
      if (more || loaded.value) showError(e)
    }
  } finally {
    if (mine === seq) loading.value = false
  }
}

async function loadTransfers(more = false): Promise<void> {
  if (more && (transfersLoading.value || !transfersNext.value)) return
  const mine = ++tSeq
  transfersLoading.value = true
  try {
    const q = `limit=${LIMIT}${more ? `&before=${encodeURIComponent(transfersNext.value)}` : ''}`
    const res = await api<{ transfers: Transfer[]; next: string | null }>('GET', `${base()}/transfers?${q}`)
    if (mine !== tSeq) return
    transfers.value = more ? [...transfers.value, ...res.transfers] : res.transfers
    transfersNext.value = res.next ?? ''
    void recheck()
  } catch (e) {
    if (mine === tSeq) showError(e)
  } finally {
    if (mine === tSeq) transfersLoading.value = false
  }
}

function reset() {
  account.value = null
  snapshots.value = []
  next.value = ''
  loaded.value = false
  failed.value = false
  notFound.value = false
  transfers.value = []
  transfersNext.value = ''
  tSeq++
  transfersLoading.value = false
}
watch(accountId, () => {
  showUpdate.value = false
  manual.value = makeManual()
  reset()
  void load()
})
void load()

// 來源：扣款快照顯示支出摘要（店家或品項加日期），其餘依來源類型
function sourceText(s: Snapshot): string {
  if (s.expense) {
    const label = s.expense.merchant || s.expense.item
    const d = s.expense.occurred_on
    return [label, `${d.slice(5, 7)}/${d.slice(8, 10)}`].filter(Boolean).join(' ')
  }
  return SOURCES[s.source] ?? s.source
}
const isNeg = (s: string) => s.startsWith('-')
const signed = (s: string) => formatMoney(s, { sign: true, currency: cur.value })

// 修改或作廢快照
const selected = ref<Snapshot | null>(null)
const showDetail = computed({
  get: () => selected.value !== null,
  set: (v: boolean) => {
    if (!v) selected.value = null
  },
})
function saved() {
  selected.value = null
  void load()
}
// 表單關閉後確認才成功時重新載入；已離開頁面就不載入
let unmounted = false
function refreshIfMounted() {
  if (!unmounted) void load()
}

// 更新餘額：帳戶狀態取自 catalog，非啟用中或尚未載入時不提供
const catalog = useCatalog()
const canUpdate = computed(() => catalog.accounts.data.value?.find((a) => a.id === accountId.value)?.status === 'active')
const showUpdate = ref(false)
// 表單隨面板關閉而卸載，但請求照常完成，所以成功後的關閉、重新載入與提示由 onSaved 處理，不靠表單的事件。
// stale（較早的不同內容已儲存）由表單顯示自己的提示，不顯示「已更新」。換帳戶時重建，不沿用上一個帳戶的 ID。
function makeManual() {
  const owner = accountId.value
  const m = useManualCreate<BalanceDraft>({
    onSaved(outcome) {
      if (outcome === 'created') showNotice('已更新')
      // 只處理它所屬的帳戶：已切到別的帳戶就不關閉那邊的面板或重新載入
      if (unmounted || accountId.value !== owner) return
      // 切走再切回時面板已換成新的：舊請求只重新載入，不關閉新開的面板
      if (manual.value === m) showUpdate.value = false
      void load()
    },
  })
  return m
}
const manual = shallowRef(makeManual())

// 捲到底自動載入更多
const sentinel = ref<HTMLElement | null>(null)
const tSentinel = ref<HTMLElement | null>(null)
let observer: IntersectionObserver | undefined
onMounted(() => {
  if (typeof IntersectionObserver === 'undefined' || !sentinel.value) return
  observer = new IntersectionObserver((entries) => {
    for (const e of entries) {
      if (!e.isIntersecting) continue
      if (e.target === tSentinel.value) void loadTransfers(true)
      else void load(true)
    }
  })
  observer.observe(sentinel.value)
  if (tSentinel.value) observer.observe(tSentinel.value)
})
// 新一頁載入後哨兵若仍在畫面內，重新觀察以再觸發一次
async function recheck() {
  await nextTick()
  for (const el of [sentinel.value, tSentinel.value]) {
    if (!el || !observer) continue
    observer.unobserve(el)
    observer.observe(el)
  }
}
onBeforeUnmount(() => {
  unmounted = true
  observer?.disconnect()
})
</script>

<template>
  <section class="page">
    <header class="head">
      <button type="button" class="back tap" aria-label="回總覽" @click="goBackOr(router, '/overview?tab=nw')"><Icon name="back" /></button>
      <h1 class="title" data-testid="ad-name">{{ account?.name ?? '帳戶' }}</h1>
      <button v-if="account && canUpdate" type="button" class="add tap" aria-label="更新餘額" @click="showUpdate = true"><Icon name="plus" /></button>
    </header>
    <div v-if="account" class="bal">
      <span class="amt" :class="{ neg: account.balance !== null && isNeg(account.balance) }" data-testid="ad-balance">{{
        account.balance === null ? '—' : formatMoney(account.balance, { currency: cur })
      }}</span>
      <span class="asof" data-testid="ad-asof">{{ account.as_of ? formatDateY(account.as_of, today) : '尚未更新' }}</span>
    </div>

    <Card v-if="notFound">
      <p class="muted" data-testid="ad-notfound">找不到帳戶</p>
    </Card>
    <Card v-if="!notFound">
        <p v-if="failed && !loaded" class="err" role="alert">
          載入失敗 <button class="link tap" type="button" @click="load()">重試</button>
        </p>
        <template v-else-if="loaded">
          <p v-if="snapshots.length === 0" class="muted" data-testid="ad-empty">沒有餘額紀錄</p>
          <ul v-else class="list">
            <li v-for="s in snapshots" :key="s.id" class="item">
              <button type="button" class="row tap" data-testid="ad-row" @click="selected = s">
                <span class="date">{{ formatDateY(s.date, today) }}</span>
                <span class="after">{{ formatMoney(s.amount, { currency: cur }) }}</span>
                <span class="chg" :class="{ neg: s.change !== null && isNeg(s.change) }">{{ s.change === null ? '' : signed(s.change) }}</span>
                <span class="src">{{ sourceText(s) }}</span>
              </button>
            </li>
          </ul>
        </template>
        <p v-else class="muted">載入中…</p>
    </Card>
    <div v-if="next && !notFound" class="more">
      <Button variant="secondary" :disabled="loading" @click="load(true)">載入更多</Button>
    </div>
    <div ref="sentinel" class="sentinel" />

    <template v-if="hasTransfers && !notFound">
        <h2 class="sub">轉移</h2>
        <Card>
          <p v-if="transfers.length === 0 && !transfersLoading" class="muted">沒有轉移紀錄</p>
          <p v-else-if="transfers.length === 0" class="muted">載入中…</p>
          <ul v-else class="list">
            <li v-for="t in transfers" :key="t.id" class="item trow" data-testid="ad-transfer">
              <span class="date">{{ formatDateY(t.date, today) }}</span>
              <span class="src">{{ [t.counterparty_name, t.note].filter(Boolean).join(' · ') }}</span>
              <span class="chg" :class="{ neg: isNeg(t.amount) }">{{ signed(t.amount) }}</span>
            </li>
          </ul>
        </Card>
        <div v-if="transfersNext" class="more">
          <Button variant="secondary" :disabled="transfersLoading" @click="loadTransfers(true)">載入更多</Button>
        </div>
    </template>
    <div ref="tSentinel" class="sentinel" />

    <Sheet v-model="showUpdate" title="更新餘額">
      <UpdateBalanceForm
        v-if="account"
        :manual="manual"
        :account-id="account.id"
        :type="account.type"
        :currency="account.currency"
        :balance="account.balance"
        @cancel="showUpdate = false"
      />
    </Sheet>
    <Sheet v-model="showDetail" title="修改餘額">
      <PostedBalanceLine
        v-if="selected && account"
        :key="selected.id"
        :snapshot="{ id: selected.id, date: selected.date, amount: selected.amount, account_id: account.id, source: selected.source }"
        :account-name="account.name"
        :currency="account.currency"
        :refresh="refreshIfMounted"
        @saved="saved"
        @cancel="selected = null"
      />
    </Sheet>
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; display: flex; flex-direction: column; gap: 12px; }
.head { display: flex; align-items: center; gap: 8px; padding: 0 4px; }
.title { font-size: var(--fs-xl); font-weight: 700; margin: 0; flex: 1; min-width: 0; }
.bal { display: flex; align-items: baseline; gap: 8px; padding: 0 4px; font-variant-numeric: tabular-nums; }
.bal .amt { font-size: var(--fs-xl); font-weight: 700; }
.asof { font-size: var(--fs-sm); color: var(--text-muted); }
.back { background: none; border: 0; font-size: var(--fs-2xl); color: var(--accent); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; }
.add { background: none; border: 0; color: var(--accent); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.sub { font-size: var(--fs-body); font-weight: 700; margin: 8px 4px 0; }
.list { list-style: none; margin: 0; padding: 0; }
.item { border-bottom: 1px solid var(--border); }
.item:last-child { border-bottom: 0; }
.row { display: grid; grid-template-columns: auto auto auto 1fr; gap: 8px; align-items: baseline; width: 100%; padding: 8px 0; border: 0; background: none; color: inherit; font: inherit; font-size: var(--fs-body-sm); text-align: left; cursor: pointer; }
.trow { display: grid; grid-template-columns: auto 1fr auto; gap: 8px; align-items: baseline; padding: 8px 0; font-size: var(--fs-body-sm); }
.date { color: var(--text-muted); font-size: var(--fs-sm); min-width: 44px; white-space: nowrap; }
.src { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text-muted); font-size: var(--fs-sm); }
.chg, .after { font-variant-numeric: tabular-nums; text-align: right; white-space: nowrap; }
.after { min-width: 64px; font-weight: 600; }
.row .src { text-align: right; }
.neg { color: var(--danger); }
.link { background: none; border: 0; color: var(--accent); font: inherit; font-size: var(--fs-md); font-weight: 600; cursor: pointer; padding: 0; }
.err { color: var(--danger); font-size: var(--fs-md); margin: 0; }
.muted { margin: 0; font-size: var(--fs-md); color: var(--text-muted); }
.more { display: flex; justify-content: center; }
.sentinel { height: 1px; }
</style>
