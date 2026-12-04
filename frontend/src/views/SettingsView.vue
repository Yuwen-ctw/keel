<script setup lang="ts">
import Icon from '../components/Icon.vue'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { currentUser, signOutAll } from '../lib/auth'
import { currentVersion, fetchLatestVersion } from '../lib/version'
import { fetchTodayUsage } from '../lib/aiUsage'
import { resetSession } from '../lib/session'
import { showNotice } from '../lib/notice'
import Button from '../components/Button.vue'
import { FONT_SIZES, fontSize, setFontSize } from '../lib/fontSize'
import { listBackTo } from '../lib/listBack'

const route = useRoute()
const router = useRouter()

// 複製成功時圖示暫時換成打勾；失敗時提示長按手動複製（帳號 ID 已完整顯示、可選取）
const copied = ref(false)
let copiedTimer: ReturnType<typeof setTimeout> | undefined
async function copyUid() {
  try {
    await navigator.clipboard.writeText(currentUser.value?.uid ?? '')
    copied.value = true
    clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => (copied.value = false), 2000)
  } catch {
    showNotice('無法複製，請長按帳號 ID 手動複製')
  }
}
onBeforeUnmount(() => clearTimeout(copiedTimer))

async function logout() {
  await signOutAll().catch(() => {})
  resetSession()
  await router.replace('/login')
}

const items = [
  { to: '/settings/accounts', label: '帳戶', hint: '現金、證券、貸款、信用卡' },
  { to: '/settings/categories', label: '分類', hint: '消費類型、預算、收入類型、標籤' },
  { to: '/settings/budget-rules', label: '預算規則', hint: '消費類型歸入哪個預算' },
  { to: '/settings/prices', label: '價格與匯率', hint: '持有標的價格與美元匯率' },
  { to: '/settings/recurring', label: '週期性範本', hint: '房租、訂閱、薪資' },
  { to: '/settings/nutrient-targets', label: '營養素門檻', hint: '熱量上限、蛋白質下限' },
  { to: '/settings/foods', label: '食品資料庫', hint: '食品、自訂組合' },
  { to: '/settings/instructions', label: '分析指示', hint: 'AI 分析時遵守的規則' },
]
const current = computed(() => items.find((i) => route.path === i.to || route.path.startsWith(i.to + '/')))
// 子頁（例如某項食品）返回所屬清單；上一頁就是清單時沿用它的網址，保留搜尋關鍵字
const back = computed(() => {
  const c = current.value
  if (!c || route.path === c.to) return { to: '/settings', label: '回到設定選單' }
  return { to: listBackTo(c.to), label: `回到${c.label}` }
})

// 當前版本是這個畫面建置時的版本，最新版本是伺服器的版本；兩者不同代表畫面是舊的。
const appVersion = currentVersion()
const latestVersion = ref<string | null>(null)
// 今日 AI 用量每次回到選單都重新讀取，反映剛才的對話。
const todayUsage = ref<string | null>(null)
let usageSeq = 0
async function loadTodayUsage() {
  const seq = ++usageSeq
  todayUsage.value = null
  const text = await fetchTodayUsage()
  if (seq === usageSeq) todayUsage.value = text
}

// 版本與用量只在設定選單顯示：直接進入子頁時不讀取，回到選單時才讀；版本只讀一次。
let versionRequested = false
watch(
  current,
  async (c) => {
    if (c) return
    void loadTodayUsage()
    if (versionRequested) return
    versionRequested = true
    latestVersion.value = await fetchLatestVersion()
  },
  { immediate: true },
)
</script>

<template>
  <section class="page">
    <header class="head">
      <router-link v-if="current" :to="back.to" class="back" :aria-label="back.label">
        <Icon name="back" />
      </router-link>
      <h1 class="title">{{ current ? current.label : '設定' }}</h1>
    </header>

    <router-view v-if="current" />
    <ul v-else class="menu">
      <li v-for="i in items" :key="i.to">
        <router-link :to="i.to" class="item">
          <span class="label">{{ i.label }}</span>
          <span class="hint">{{ i.hint }}</span>
        </router-link>
      </li>
    </ul>

    <section v-if="!current" class="block" aria-label="顯示">
      <h2 class="block-title">顯示</h2>
      <div class="row">
        <span class="label">字體大小</span>
        <div class="seg" role="group" aria-label="字體大小">
          <button
            v-for="s in FONT_SIZES"
            :key="s.key"
            type="button"
            class="segbtn"
            :aria-pressed="fontSize === s.key"
            @click="setFontSize(s.key)"
          >
            {{ s.label }}
          </button>
        </div>
      </div>
      <div class="row">
        <span class="label">金額單位</span>
        <span class="value">新台幣（美元另標 US$）</span>
      </div>
    </section>

    <section v-if="!current && currentUser" class="block" aria-label="帳號">
      <h2 class="block-title">帳號</h2>
      <div class="row">
        <span class="label">Email</span>
        <span class="value">{{ currentUser.email }}</span>
      </div>
      <div class="row">
        <span class="label">帳號 ID</span>
        <span class="uid-line">
          <span class="value uid" data-testid="uid">{{ currentUser.uid }}</span>
          <button type="button" class="copy" aria-label="複製帳號 ID" @click="copyUid">
            <Icon :name="copied ? 'check' : 'copy'" />
          </button>
        </span>
      </div>
      <div class="row">
        <span class="label">今日 AI 用量</span>
        <span class="value">{{ todayUsage ?? '讀取中…' }}</span>
      </div>
      <Button variant="secondary" block @click="logout">登出</Button>
    </section>

    <section v-if="!current" class="block" aria-label="版本" data-testid="version">
      <h2 class="block-title">版本</h2>
      <div class="versions">
        <div class="row">
          <span class="label">當前版本</span>
          <span class="ver">{{ appVersion }}</span>
        </div>
        <div class="row latest">
          <span class="label">最新版本</span>
          <span class="ver">{{ latestVersion ?? '讀取中…' }}</span>
        </div>
      </div>
    </section>
  </section>
</template>

<style scoped>
.page {
  padding: 20px var(--gutter);
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.head {
  display: flex;
  align-items: center;
  gap: 4px;
}
.title {
  font-size: var(--fs-2xl);
  font-weight: 700;
}
.back {
  width: var(--tap);
  height: var(--tap);
  margin-left: -10px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--text);
}
.menu {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.item {
  min-height: var(--tap);
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 2px;
  padding: 10px 16px;
  background: var(--bg);
  border: 1px solid var(--border);
  border-radius: var(--radius-card-sm);
  color: var(--text);
  text-decoration: none;
}
.label {
  font-weight: 600;
}
.hint {
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.block {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 14px 16px;
  background: var(--bg);
  border: 1px solid var(--border);
  border-radius: var(--radius-card-sm);
}
.block-title {
  font-size: var(--fs-lg);
  font-weight: 700;
}
.row {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.value {
  overflow-wrap: anywhere;
}
/* 當前與最新版本左右並排、不換行；字級隨卡片寬度縮小，最大 --fs-sm */
.versions {
  container-type: inline-size;
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
.versions .latest {
  text-align: right;
}
.ver {
  white-space: nowrap;
  font-size: min(var(--fs-sm), 4cqi);
  font-variant-numeric: tabular-nums;
}
.uid-line {
  display: flex;
  align-items: center;
  gap: 8px;
}
.seg {
  display: flex;
  gap: 6px;
}
.segbtn {
  flex: 1;
  min-height: var(--tap);
  padding: 0 14px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-tag);
  background: var(--bg);
  color: var(--text);
  font: inherit;
}
.segbtn[aria-pressed='true'] {
  background: var(--accent-soft);
  border-color: var(--accent);
  color: var(--accent-strong);
  font-weight: 600;
}
.uid {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
  user-select: all;
}
.copy {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: var(--tap);
  height: var(--tap);
  padding: 0;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-control);
  background: var(--bg);
  color: var(--text);
  cursor: pointer;
}
</style>
