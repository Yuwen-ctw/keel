<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, ApiError } from '../lib/api'
import { reloadCatalog } from '../lib/catalog'
import { refreshDraftSummary } from '../lib/draftSummary'
import { errorMessage, showError } from '../lib/notice'
import { requestReapply } from '../lib/reapplyQueue'
import { foodUpdateIds, type SettingsPayload } from '../lib/settingsOps'
import Button from '../components/Button.vue'
import DraftCard from '../components/DraftCard.vue'

interface Item {
  id: string
}

const items = ref<Item[]>([])
const next = ref('')
const loading = ref(false)
const loaded = ref(false)
const selected = ref<string[]>([])
const failures = ref<Record<string, string>>({})
const running = ref(false)

async function load(more = false): Promise<void> {
  if (loading.value) return
  loading.value = true
  try {
    const q = more && next.value ? `&before=${encodeURIComponent(next.value)}` : ''
    const res = await api<{ items: Item[]; next: string }>('GET', `/v1/events?status=draft&limit=20${q}`)
    items.value = more ? [...items.value, ...res.items.filter((x) => !items.value.some((y) => y.id === x.id))] : res.items
    next.value = res.next ?? ''
    loaded.value = true
  } catch (e) {
    showError(e)
  } finally {
    loading.value = false
  }
}
void load()

function remove(id: string) {
  items.value = items.value.filter((x) => x.id !== id)
  selected.value = selected.value.filter((x) => x !== id)
  delete failures.value[id]
}

const allSelected = computed(() => items.value.length > 0 && selected.value.length === items.value.length)
function toggleAll() {
  selected.value = allSelected.value ? [] : items.value.map((x) => x.id)
}

// 依序確認；失敗的留在列表並顯示原因（conflict 代表已不是草稿，視為完成）
async function batchConfirm() {
  if (running.value || selected.value.length === 0) return
  running.value = true
  failures.value = {}
  const ids = [...selected.value]
  const foods: string[] = []
  for (const id of ids) {
    try {
      await api('POST', `/v1/events/${id}/confirm`)
      // 設定變更草稿修改了食品時，收集起來，全部跑完後一次排入「套用到過去紀錄」的詢問
      try {
        const ev = await api<{ payload?: { settings?: SettingsPayload } }>('GET', `/v1/events/${id}`)
        foods.push(...foodUpdateIds(ev.payload?.settings))
      } catch {
        // 讀不到就不詢問這筆的食品
      }
      remove(id)
    } catch (e) {
      if (e instanceof ApiError && e.code === 'conflict') {
        // 重新讀取：已不是草稿才視為完成，否則（如修改目標已作廢）保留並顯示原因
        let status = 'draft'
        try {
          status = (await api<{ status: string }>('GET', `/v1/events/${id}`)).status
        } catch {
          // 讀不到就當作仍是草稿
        }
        if (status !== 'draft') remove(id)
        else failures.value[id] = e.message
      } else failures.value[id] = errorMessage(e)
    }
  }
  running.value = false
  if (foods.length > 0) void requestReapply([...new Set(foods)])
  // 確認的設定變更草稿可能改了分類，無條件重新載入分類快取
  reloadCatalog()
  await refreshDraftSummary()
}
</script>

<template>
  <section class="page">
    <header class="top">
      <h1 class="title">待審核</h1>
      <div v-if="items.length" class="bulk">
        <label class="all">
          <input type="checkbox" :checked="allSelected" @change="toggleAll" />
          <span>全選</span>
        </label>
        <Button :disabled="running || selected.length === 0" @click="batchConfirm">
          批次確認{{ selected.length ? `（${selected.length}）` : '' }}
        </Button>
      </div>
    </header>

    <p v-if="loaded && items.length === 0" class="empty">沒有待審核的草稿</p>

    <ul class="list">
      <li v-for="it in items" :key="it.id" class="item">
        <label class="pick">
          <input v-model="selected" type="checkbox" data-select :value="it.id" :aria-label="'選取草稿'" />
        </label>
        <div class="card">
          <DraftCard :event-id="it.id" @changed="(e) => e.status !== 'draft' && remove(it.id)" />
          <p v-if="failures[it.id]" class="fail" role="alert">{{ failures[it.id] }}</p>
        </div>
      </li>
    </ul>

    <div v-if="next" class="more">
      <Button variant="secondary" :disabled="loading" @click="load(true)">載入更多</Button>
    </div>
  </section>
</template>

<style scoped>
.page {
  padding: 20px var(--gutter);
  overflow-y: auto;
  height: 100%;
}
.top {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin-bottom: 16px;
}
.title {
  font-size: 22px;
  font-weight: 700;
}
.bulk {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.all {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-height: var(--tap);
}
.all input,
.pick input {
  width: 22px;
  height: 22px;
}
.list {
  list-style: none;
  padding: 0;
  margin: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.item {
  display: flex;
  align-items: flex-start;
  gap: 4px;
}
.pick {
  display: flex;
  align-items: center;
  justify-content: center;
  width: var(--tap);
  height: var(--tap);
  flex: none;
}
.card {
  flex: 1;
  min-width: 0;
}
.fail {
  margin-top: 6px;
  color: var(--danger);
  font-size: 13px;
}
.empty {
  color: var(--text-muted);
}
.more {
  margin-top: 16px;
  display: flex;
  justify-content: center;
}
</style>
