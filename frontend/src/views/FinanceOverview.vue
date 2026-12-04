<script setup lang="ts">
import { provide, reactive, ref } from 'vue'
import { todayTaipei } from '../lib/dates'
import BudgetPanel from '../components/overview/BudgetPanel.vue'
import NetWorthPanel from '../components/overview/NetWorthPanel.vue'
import InvestmentPanel from '../components/overview/InvestmentPanel.vue'

type Tab = 'budget' | 'nw' | 'inv'
const tabs: { key: Tab; label: string }[] = [
  { key: 'budget', label: '預算執行' },
  { key: 'nw', label: '資產負債' },
  { key: 'inv', label: '投資組合' },
]

const today = todayTaipei()
// 進入總覽一律停在預算執行，避免開頁就顯示淨值；分頁第一次被選到才掛載（才查詢），之後保留不重查
const tab = ref<Tab>('budget')
const opened = reactive(new Set<Tab>(['budget']))
function goTab(t: Tab) {
  opened.add(t)
  tab.value = t
}
provide('overviewGoTab', goTab)
</script>

<template>
  <section class="page">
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

    <BudgetPanel v-if="opened.has('budget')" v-show="tab === 'budget'" />
    <NetWorthPanel v-if="opened.has('nw')" v-show="tab === 'nw'" />
    <InvestmentPanel v-if="opened.has('inv')" v-show="tab === 'inv'" />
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
