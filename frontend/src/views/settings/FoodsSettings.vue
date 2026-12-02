<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { formatNutrient, listArchivedFoods, type Food } from '../../lib/diet'
import { useResource } from '../../lib/useResource'
import { useFoodSearch } from '../../lib/useFoodSearch'
import Button from '../../components/Button.vue'
import { useRoute, useRouter } from 'vue-router'
import { FOOD_KINDS, FOOD_TAGS, isFoodTag, sourceText, type FoodTag } from '../../lib/foodLabels'

const route = useRoute()
const router = useRouter()
// 沒有關鍵字時只列我的食品，有關鍵字時含衛福部；每頁 20 筆，可載入更多
// 來源標籤由後端決定範圍（衛福部只查衛福部，其他只查我的食品）
// 關鍵字與標籤同步到網址 ?q=&tag=，從食品頁返回清單時保留；網址中不合法的標籤視為全部
const tag = ref<FoodTag | undefined>(isFoodTag(route.query.tag) ? route.query.tag : undefined)
const search = useFoodSearch({
  pageSize: 20,
  scope: () => (search.q.value.trim() ? 'all' : 'mine'),
  tag: () => tag.value,
  emptyQuery: 'list',
  initialQuery: typeof route.query.q === 'string' ? route.query.q : '',
})
const { q } = search
void search.reload()
function syncUrl() {
  const keyword = q.value.trim()
  void router.replace({ query: { ...(keyword ? { q: keyword } : {}), ...(tag.value ? { tag: tag.value } : {}) } })
}
watch(q, syncUrl)
// 網址中不合法的標籤（手動改出來的）視為全部，並從網址移除
if (route.query.tag !== undefined && !tag.value) syncUrl()
// 再點已選的標籤回到全部
function pickTag(t: FoodTag | undefined) {
  tag.value = t === tag.value ? undefined : t
  syncUrl()
  void search.reload()
}
// 已封存的食物：展開時才載入
// 展開狀態記在 sessionStorage，從編輯頁回來時保留（連續解除封存時不必重新展開）
const ARCHIVED_KEY = 'foods.showArchived'
function readShowArchived(): boolean {
  try {
    return sessionStorage.getItem(ARCHIVED_KEY) === '1'
  } catch {
    return false
  }
}
const showArchived = ref(readShowArchived())
const archived = useResource<Food[] | null>(() => (showArchived.value ? listArchivedFoods(q.value.trim()) : Promise.resolve(null)))
function toggleArchived() {
  showArchived.value = !showArchived.value
  try {
    sessionStorage.setItem(ARCHIVED_KEY, showArchived.value ? '1' : '0')
  } catch {
    // 無法儲存時只影響回到頁面後的展開狀態
  }
  if (showArchived.value) void archived.reload()
}

// 已封存清單跟著關鍵字重查（我的食品清單由 useFoodSearch 自己防抖重查）
let timer: ReturnType<typeof setTimeout> | undefined
watch(q, () => {
  clearTimeout(timer)
  timer = setTimeout(() => {
    if (showArchived.value) void archived.reload()
  }, 250)
})
onScopeDispose(() => clearTimeout(timer))

const groups = computed(() => {
  const all = search.items.value
  return [
    ...FOOD_KINDS.map((k) => ({ ...k, items: all.filter((f) => f.owner !== 'tfda' && f.kind === k.key) })),
    { key: 'tfda', label: '衛福部食品', items: all.filter((f) => f.owner === 'tfda') },
  ].filter((g) => g.items.length)
})
const foodLink = (f: Food) => (f.owner === 'tfda' ? `/settings/foods/tfda/${f.id}` : `/settings/foods/${f.id}`)
</script>

<template>
  <div class="st-page">
    <div class="st-bar">
      <input v-model="q" class="fs-q" type="search" placeholder="搜尋食物" aria-label="搜尋食物" />
      <Button variant="primary" @click="router.push('/settings/foods/new')">新增</Button>
    </div>
    <div class="fs-tags" role="group" aria-label="來源">
      <button type="button" class="st-tab" data-testid="food-tag" :aria-pressed="!tag" @click="pickTag(undefined)">全部</button>
      <button
        v-for="t in FOOD_TAGS"
        :key="t.key"
        type="button"
        class="st-tab"
        data-testid="food-tag"
        :aria-pressed="tag === t.key"
        @click="pickTag(t.key)"
      >{{ t.label }}</button>
    </div>

    <p v-if="search.error.value" class="st-err" role="alert">
      {{ search.error.value }}
      <button type="button" class="st-link" @click="search.reload()">重試</button>
    </p>
    <p v-else-if="search.loading.value && !search.items.value.length" class="st-muted">載入中…</p>
    <p v-else-if="groups.length === 0" class="st-muted">無符合的食物</p>
    <template v-else>
      <section v-for="g in groups" :key="g.key" class="fs-group" :aria-label="g.label">
        <h2 class="fs-title">{{ g.label }}</h2>
        <ul class="st-list">
          <li v-for="f in g.items" :key="f.id">
            <router-link :to="foodLink(f)" class="st-row fs-row" data-testid="food-row">
              <span class="st-main">
                <span>
                  {{ f.name }}<template v-if="f.brand">　{{ f.brand }}</template>
                  <span v-if="f.owner === 'tfda'" class="fs-tag" data-testid="tfda-tag">衛福部</span>
                </span>
                <span class="st-sub">
                  每 {{ f.base_amount }} {{ f.base_unit }}　{{ formatNutrient(f.nutrients.energy) }} kcal　{{ sourceText(f) }}
                </span>
              </span>
            </router-link>
          </li>
        </ul>
      </section>
      <p v-if="search.loadMoreError.value" class="st-err" role="alert">{{ search.loadMoreError.value }}</p>
      <button
        v-if="search.hasMore.value"
        type="button"
        class="st-link fs-more"
        data-testid="food-load-more"
        :disabled="search.loadingMore.value"
        @click="search.loadMore()"
      >
        {{ search.loadingMore.value ? '載入中…' : '載入更多' }}
      </button>
    </template>

    <section class="fs-group" aria-label="已封存">
      <button type="button" class="st-link fs-toggle" data-testid="archived-toggle" :aria-expanded="showArchived" @click="toggleArchived">
        已封存
      </button>
      <template v-if="showArchived">
        <p v-if="archived.error.value" class="st-err" role="alert">
          {{ archived.error.value.message }}
          <button type="button" class="st-link" @click="archived.reload()">重試</button>
        </p>
        <p v-else-if="!archived.data.value" class="st-muted">載入中…</p>
        <p v-else-if="archived.data.value.length === 0" class="st-muted">無已封存的食物</p>
        <ul v-else class="st-list">
          <li v-for="f in archived.data.value" :key="f.id">
            <router-link :to="`/settings/foods/${f.id}`" class="st-row fs-row" data-testid="archived-food-row">
              <span class="st-main">
                <span>{{ f.name }}<template v-if="f.brand">　{{ f.brand }}</template></span>
              </span>
            </router-link>
          </li>
        </ul>
      </template>
    </section>
  </div>
</template>

<style scoped>
.fs-q {
  flex: 1;
  min-width: 140px;
  min-height: var(--tap);
  padding: 0 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-card-sm);
  background: var(--bg);
  color: var(--text);
  font: inherit;
}
.fs-tags {
  display: flex;
  gap: 8px;
  overflow-x: auto;
  scrollbar-width: none;
  margin: 0 calc(-1 * var(--gutter));
  padding: 0 var(--gutter);
}
.fs-tags .st-tab {
  flex: none;
  white-space: nowrap;
}
.fs-group {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.fs-title {
  font-size: var(--fs-body);
  font-weight: 700;
}
.fs-toggle {
  align-self: flex-start;
}
.fs-more {
  align-self: center;
  min-height: var(--tap);
}
.fs-tag {
  margin-left: 8px;
  padding: 1px 8px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-tag);
  font-size: var(--fs-sm);
}
.fs-row {
  color: inherit;
  text-decoration: none;
}
</style>
