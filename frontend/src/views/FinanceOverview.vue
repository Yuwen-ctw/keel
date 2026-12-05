<script setup lang="ts">
import { computed, inject, nextTick, onMounted, provide, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { todayTaipei } from '../lib/dates'
import {
  currentHistoryPosition,
  overviewQuery,
  parseOverviewQuery,
  saveOverviewScroll,
  type BudgetPeriod,
  type OverviewTab,
} from '../lib/overviewNav'
import BudgetPanel from '../components/overview/BudgetPanel.vue'
import NetWorthPanel from '../components/overview/NetWorthPanel.vue'
import InvestmentPanel from '../components/overview/InvestmentPanel.vue'

const tabs: { key: OverviewTab; label: string }[] = [
  { key: 'budget', label: '預算執行' },
  { key: 'nw', label: '資產負債' },
  { key: 'inv', label: '投資組合' },
]

const today = todayTaipei()
const route = useRoute()
const router = useRouter()
// 分頁與期間記在網址，重新整理、返回都停在原處；分頁第一次被選到才掛載（才查詢），之後保留不重查
const nav = computed(() => parseOverviewQuery(route.query))
const tab = computed(() => nav.value.tab)
const period = computed(() => nav.value.period)
const opened = reactive(new Set<OverviewTab>())
watch(tab, (t) => opened.add(t), { immediate: true })
// 資料回來前切到別的分頁，就不再套用舊的捲動位置
watch(tab, () => { restore = undefined })

// 切換分頁與期間以 replace 更新網址，不增加瀏覽紀錄
function goTab(t: OverviewTab) {
  router.replace({ query: overviewQuery(t, period.value) })
}
function setPeriod(p: BudgetPeriod) {
  router.replace({ query: overviewQuery(tab.value, p) })
}
provide('overviewGoTab', goTab)

// 以上一頁／下一頁回到總覽時，目前分頁第一次顯示資料後恢復捲動位置（捲動的是 AppShell 的 .content）
const el = ref<HTMLElement | null>(null)
const scroller = () => el.value?.closest('.content') ?? null
const myPos = currentHistoryPosition()
// 由 OverviewView 在換頁進入時取出（見 OverviewView.vue）
let restore = inject<() => number | undefined>('overviewRestore', () => undefined)()
// .content 跨路由共用：進入總覽先回到最上方，以上一頁／下一頁回來的在資料顯示後再恢復
onMounted(() => {
  const c = scroller()
  if (c) c.scrollTop = 0
})
function onReady(t: OverviewTab) {
  if (restore === undefined || t !== tab.value) return
  const top = restore
  restore = undefined
  void nextTick(() => {
    const c = scroller()
    if (c) c.scrollTop = top
  })
}
onBeforeRouteLeave(() => {
  saveOverviewScroll(myPos, scroller()?.scrollTop ?? 0)
})
</script>

<template>
  <section ref="el" class="page">
    <header class="head">
      <h1 class="title">總覽</h1>
      <span class="date">{{ today.replaceAll('-', '/') }}</span>
    </header>

    <div class="seg" role="group" aria-label="財務區塊">
      <button
        v-for="t in tabs"
        :key="t.key"
        type="button"
        class="seg-btn"
        :aria-pressed="tab === t.key"
        @click="goTab(t.key)"
      >{{ t.label }}</button>
    </div>

    <BudgetPanel
      v-if="opened.has('budget')"
      v-show="tab === 'budget'"
      :period="period"
      @update:period="setPeriod"
      @ready="onReady('budget')"
    />
    <NetWorthPanel v-if="opened.has('nw')" v-show="tab === 'nw'" @ready="onReady('nw')" />
    <InvestmentPanel v-if="opened.has('inv')" v-show="tab === 'inv'" @ready="onReady('inv')" />
  </section>
</template>

<style scoped>
.page { padding: 20px var(--gutter) 16px; max-width: var(--content-max); margin: 0 auto; display: flex; flex-direction: column; gap: 14px; }
.head { display: flex; justify-content: space-between; align-items: center; padding: 0 4px; }
.title { font-size: var(--fs-2xl); font-weight: 700; margin: 0; }
.date { font-size: var(--fs-sm); color: var(--text-muted); }
.seg { display: flex; gap: 4px; padding: 4px; background: var(--border); border-radius: var(--radius-control); }
.seg-btn { flex: 1; min-height: var(--tap); border: 0; border-radius: var(--radius-tag); background: transparent; color: var(--text-muted); font: inherit; font-size: var(--fs-body-sm); cursor: pointer; }
.seg-btn[aria-pressed='true'] { background: var(--bg); color: var(--text); font-weight: 600; box-shadow: 0 1px 2px rgb(0 0 0 / 8%); }
</style>
