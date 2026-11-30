<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { Food, FoodScope } from '../lib/diet'
import { useFoodSearch } from '../lib/useFoodSearch'
import Button from './Button.vue'

const props = defineProps<{ pageSize: number; label?: string; labelledby?: string; exclude?: string[]; disabled?: boolean; scope?: FoodScope; hideCancel?: boolean }>()
const emit = defineEmits<{ pick: [food: Food]; cancel: [] }>()

const search = useFoodSearch({ pageSize: props.pageSize, scope: () => props.scope ?? 'all', emptyQuery: 'none' })
const { q, hasMore, loadingMore, loadMoreError, error } = search
const results = computed(() => search.items.value.filter((f) => !props.exclude?.includes(f.id)))
// 已查完且沒有可選的結果（輸入中、載入中、失敗時不顯示）
const empty = computed(
  () =>
    q.value.trim() !== '' &&
    !search.pending.value &&
    !search.loading.value &&
    !error.value &&
    results.value.length === 0 &&
    !hasMore.value,
)

const input = ref<HTMLInputElement | null>(null)
onMounted(() => input.value?.focus())

function pick(f: Food) {
  if (props.disabled) return
  emit('pick', f)
}
</script>

<template>
  <section class="fp" :aria-label="labelledby ? undefined : label" :aria-labelledby="labelledby" @keydown.esc.prevent="emit('cancel')">
    <input
      ref="input"
      v-model="q"
      type="search"
      placeholder="搜尋食品"
      aria-label="搜尋食品"
      :disabled="disabled"
      @keydown.enter.prevent
    />
    <p v-if="error" class="fp-err" role="alert">
      {{ error }}
      <button type="button" class="fp-retry" @click="search.reload()">重試</button>
    </p>
    <p v-else-if="empty" class="fp-muted">無符合的食品</p>
    <ul v-if="results.length" class="fp-results">
      <li v-for="f in results" :key="f.id">
        <button type="button" class="fp-pick" data-testid="food-pick" :disabled="disabled" @click="pick(f)">
          <span>{{ f.name }}<template v-if="f.brand">　{{ f.brand }}</template></span>
          <span v-if="f.owner === 'tfda'" class="fp-chip" data-testid="tfda-tag">衛福部</span>
        </button>
      </li>
    </ul>
    <p v-if="loadMoreError" class="fp-err" role="alert">{{ loadMoreError }}</p>
    <button
      v-if="hasMore"
      type="button"
      class="fp-more"
      data-testid="food-load-more"
      :disabled="loadingMore"
      @click="search.loadMore()"
    >
      {{ loadingMore ? '載入中…' : '載入更多' }}
    </button>
    <div class="fp-actions">
      <Button v-if="!hideCancel" variant="secondary" :disabled="disabled" @click="emit('cancel')">取消</Button>
      <slot name="actions" />
    </div>
  </section>
</template>

<style scoped>
.fp {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius-control);
}
.fp input {
  min-height: var(--tap);
  padding: 0 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  background: var(--bg);
  color: var(--text);
  font: inherit;
}
.fp input:disabled {
  background: var(--bg-subtle);
  color: var(--text-muted);
}
.fp-results {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
}
.fp-pick {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  min-height: var(--tap);
  padding: 0 4px;
  border: 0;
  border-bottom: 1px solid var(--border);
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.fp-pick:disabled {
  color: var(--text-muted);
  cursor: default;
}
.fp-chip {
  padding: 2px 10px;
  border-radius: var(--radius-tag);
  background: var(--bg-subtle);
  font-size: var(--fs-sm);
  color: var(--text-muted);
  white-space: nowrap;
}
.fp-more {
  align-self: center;
  min-height: var(--tap);
  padding: 0 12px;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  font-weight: 600;
  cursor: pointer;
}
.fp-more:disabled {
  color: var(--text-muted);
  cursor: default;
}
.fp-err {
  margin: 0;
  color: var(--danger);
  font-size: var(--fs-md);
}
.fp-muted {
  margin: 0;
  color: var(--text-muted);
  font-size: var(--fs-body-sm);
}
.fp-retry {
  margin-left: 8px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--accent);
  font: inherit;
  cursor: pointer;
}
.fp-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
}
</style>
