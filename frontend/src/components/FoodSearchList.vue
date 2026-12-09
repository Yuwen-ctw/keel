<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { formatNutrient, type Food } from '../lib/diet'
import type { FoodRefValue, NewFoodOption } from '../lib/mealForm'
import { useFoodSearch } from '../lib/useFoodSearch'

// @ 搜尋清單（飲食表單的品名欄與對話輸入框共用）：焦點留在輸入元件，鍵盤操作由輸入元件轉呼叫 move／pickCurrent。
// active 為 false 時不搜尋、不顯示
const props = defineProps<{ query: string; extra?: NewFoodOption[]; active: boolean }>()
const emit = defineEmits<{ pick: [FoodRefValue & { food?: Food }]; close: [] }>()

const search = useFoodSearch({ pageSize: 8, scope: () => 'all', emptyQuery: 'none' })
watch(
  () => (props.active ? props.query : ''),
  (q) => {
    search.q.value = q
  },
  { immediate: true },
)

type Row = { key: string; pick: FoodRefValue & { food?: Food }; name: string; brand: string; tag: string; energy: string }

const OWNER_TAG: Record<string, string> = { me: '我的食品', tfda: '衛福部' }

// 本草稿的新食品以名稱包含關鍵字篩選、列在最上方
const rows = computed<Row[]>(() => {
  const q = props.query.trim()
  const extra = (props.extra ?? [])
    .filter((n) => q !== '' && n.name.includes(q))
    .map<Row>((n) => ({
      key: `ref:${n.ref}`,
      pick: { id: null, ref: n.ref, name: n.name, owner: 'new', ...(n.food ? { food: n.food } : {}) },
      name: `${n.name}（新食品）`,
      brand: '',
      tag: '',
      energy: '',
    }))
  const foods = search.items.value.map<Row>((f) => ({
    key: f.id,
    pick: { id: f.id, ref: null, name: f.name, owner: f.owner, food: f },
    name: f.name,
    brand: f.brand,
    tag: OWNER_TAG[f.owner] ?? '',
    energy: `每 ${f.base_amount} ${f.base_unit} ${formatNutrient(f.nutrients.energy)} kcal`,
  }))
  return [...extra, ...foods]
})

const searching = computed(() => search.loading.value || search.pending.value)
const empty = computed(
  () => !searching.value && !search.error.value && rows.value.length === 0 && !search.hasMore.value,
)

// 目前項目：關鍵字改變時回到第一項；載入下一頁時保留位置
const current = ref(0)
watch(
  () => props.query,
  () => {
    current.value = 0
  },
)
watch(rows, (r) => {
  if (current.value >= r.length) current.value = 0
})

const uid = `fsl-${useId()}`
const optionId = (i: number) => `${uid}-${i}`

// 回傳是否移動：沒有項目（例如搜尋中）時為 false，輸入元件就不攔截方向鍵
function move(d: 1 | -1): boolean {
  const n = rows.value.length
  if (n === 0) return false
  current.value = (current.value + d + n) % n
  document.getElementById(optionId(current.value))?.scrollIntoView?.({ block: 'nearest' })
  return true
}

function pick(i: number) {
  const r = rows.value[i]
  if (r) emit('pick', r.pick)
}

function pickCurrent(): boolean {
  if (!props.active || !rows.value[current.value]) return false
  pick(current.value)
  return true
}

// 捲到接近底部時載入下一頁
function onScroll(e: Event) {
  const el = e.target as HTMLElement
  if (el.scrollTop + el.clientHeight >= el.scrollHeight - 24) void search.loadMore()
}

// 輸入元件的 aria-controls 與 aria-activedescendant：清單有項目時才有
const listId = computed(() => (props.active && rows.value.length ? uid : null))
const activeId = computed(() => (listId.value && rows.value[current.value] ? optionId(current.value) : null))

defineExpose({ move, pickCurrent, listId, activeId })
</script>

<template>
  <div v-if="active" class="fsl" @mousedown.prevent @keydown.esc.prevent="emit('close')">
    <ul v-if="rows.length" :id="uid" class="list" role="listbox" aria-label="食品" @scroll="onScroll">
      <li
        v-for="(r, i) in rows"
        :id="optionId(i)"
        :key="r.key"
        role="option"
        class="opt"
        :class="{ cur: i === current }"
        :aria-selected="i === current"
        @mouseenter="current = i"
        @click="pick(i)"
      >
        <span class="main">
          <span class="name">{{ r.name }}</span>
          <span v-if="r.brand" class="brand">{{ r.brand }}</span>
        </span>
        <span class="side">
          <span v-if="r.tag" class="tag">{{ r.tag }}</span>
          <span v-if="r.energy" class="energy">{{ r.energy }}</span>
        </span>
      </li>
      <li v-if="search.loadingMore.value" class="state" aria-hidden="true">載入中…</li>
    </ul>
    <p v-if="search.error.value" class="state err" role="alert">
      {{ search.error.value }}
      <button type="button" class="retry" @click="search.reload()">重試</button>
    </p>
    <p v-else-if="searching && rows.length === 0" class="state">搜尋中…</p>
    <p v-else-if="empty" class="state">無符合的食品</p>
    <p v-if="search.loadMoreError.value" class="state err" role="alert">{{ search.loadMoreError.value }}</p>
  </div>
</template>

<style scoped>
.fsl {
  display: flex;
  flex-direction: column;
  border: 1px solid var(--border);
  border-radius: var(--radius-control);
  background: var(--bg);
  box-shadow: 0 8px 24px var(--scrim);
  overflow: hidden;
}
.list {
  list-style: none;
  margin: 0;
  padding: 0;
  max-height: calc(var(--tap) * 6);
  overflow-y: auto;
}
.opt {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: var(--tap);
  padding: 6px 12px;
  border-bottom: 1px solid var(--border);
  cursor: pointer;
}
.opt:last-child {
  border-bottom: 0;
}
.opt.cur {
  background: var(--bg-subtle);
}
.main {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.brand,
.energy {
  font-size: var(--fs-sm);
  color: var(--text-muted);
}
.side {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 2px;
  white-space: nowrap;
}
.tag {
  padding: 2px 10px;
  border-radius: var(--radius-tag);
  background: var(--bg-subtle);
  font-size: var(--fs-sm);
  color: var(--text-muted);
}
.state {
  margin: 0;
  padding: 10px 12px;
  font-size: var(--fs-body-sm);
  color: var(--text-muted);
}
.err {
  color: var(--danger);
}
.retry {
  margin-left: 8px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  cursor: pointer;
}
</style>
