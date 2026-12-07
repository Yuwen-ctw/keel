<script setup lang="ts">
import { computed } from 'vue'
import { catalogList, categoryLabel, tagName as tagLabel, useCatalog } from '../lib/catalog'
import { formatDate } from '../lib/dates'
import { formatMoney } from '../lib/money'
import { changesText, rowDescription, rowDiff, selectedTotals, setAll, toggle, totalsText } from '../lib/batchEdit'
import type { BatchInput, BatchRow, BatchView, EventDoc } from '../lib/events'

// editable：勾選可否寫回（草稿且沒有寫回中）
const props = defineProps<{ event: EventDoc<Record<string, unknown>>; editable: boolean }>()
const emit = defineEmits<{ update: [payload: Record<string, unknown>] }>()

const catalog = useCatalog()
const expenseCats = computed(() => catalogList(catalog.expense))
const tagCats = computed(() => catalogList(catalog.tag))
const categoryName = (id: string) => categoryLabel(expenseCats.value, id)
const tagName = (id: string) => tagLabel(tagCats.value, id)
// 分類與標籤目錄都載入完成（成功或失敗）後才組變更文字與前後差異，避免顯示不完整的文字
const named = computed(() => !!expenseCats.value && !!tagCats.value)

const view = computed<BatchView>(() => (props.event.payload?.finance as BatchView | undefined) ?? { target: '', changes: {}, rows: [] })
const rows = computed(() => view.value.rows)
const isDraft = computed(() => props.event.status === 'draft')
const isConfirmed = computed(() => props.event.status === 'confirmed')

const changes = computed(() => named.value ? changesText(view.value.changes, categoryName, tagName) : '')
const totals = computed(() => totalsText(selectedTotals(rows.value)))

const applicable = computed(() => rows.value.filter((r) => r.applicable))
const allOn = computed(() => applicable.value.length > 0 && applicable.value.every((r) => r.selected))
const someOn = computed(() => !allOn.value && applicable.value.some((r) => r.selected))

// 取出使用者要的勾選值並先把勾選框還原：畫面只跟著資料變，寫回失敗時勾選維持原狀
function takeChecked(ev: Event): boolean {
  const el = ev.target as HTMLInputElement
  const want = el.checked
  el.checked = !want
  return want
}

function send(input: BatchInput) {
  emit('update', { ...props.event.payload, finance: input })
}

function onRow(r: BatchRow, ev: Event) {
  takeChecked(ev)
  send(toggle(view.value, r.line_id))
}

function onAll(ev: Event) {
  const el = ev.target as HTMLInputElement
  takeChecked(ev)
  el.indeterminate = someOn.value
  send(setAll(view.value, !allOn.value))
}

interface RowView {
  row: BatchRow
  date: string
  what: string
  amount: string
  category: string
  tags: string[]
  diff: string[] | null
}
const rowViews = computed<RowView[]>(() =>
  rows.value.map((r) => ({
    row: r,
    date: formatDate(r.occurred_on),
    what: rowDescription(r),
    amount: r.amount ? formatMoney(r.amount, { currency: r.currency === 'USD' ? 'USD' : 'TWD' }) : '',
    category: r.category_id ? categoryName(r.category_id) : '',
    tags: r.tag_ids.map(tagName).filter(Boolean),
    diff: named.value && isConfirmed.value && r.selected ? rowDiff(r, categoryName, tagName) : null,
  })),
)
</script>

<template>
  <p v-if="changes" class="changes">{{ changes }}</p>
  <p v-if="totals" class="totals">已選合計 {{ totals }}</p>
  <label v-if="isDraft" class="all" data-testid="batch-all">
    <input
      type="checkbox"
      :checked="allOn"
      :indeterminate="someOn"
      :disabled="!editable || applicable.length === 0"
      @change="onAll"
    />
    <span>全選</span>
  </label>
  <ul class="list scroll" data-testid="batch-list">
    <li
      v-for="v in rowViews"
      :key="v.row.line_id"
      class="row"
      :class="{ off: isDraft && !v.row.applicable }"
      data-testid="batch-row"
    >
      <input
        type="checkbox"
        class="box"
        :checked="v.row.selected"
        :disabled="!isDraft || !editable || !v.row.applicable"
        :aria-label="[v.date, v.what].filter(Boolean).join(' ')"
        @change="onRow(v.row, $event)"
      />
      <div class="body">
        <div class="line">
          <span class="date">{{ v.date }}</span>
          <span class="what">{{ v.what }}</span>
          <span class="amount">{{ v.amount }}</span>
        </div>
        <div class="meta">
          <span v-if="v.category">{{ v.category }}</span>
          <span v-for="(t, i) in v.tags" :key="i">#{{ t }}</span>
          <span v-if="isDraft && !v.row.applicable" class="reason">{{ v.row.reason }}</span>
        </div>
        <template v-if="v.diff">
          <span v-for="(d, i) in v.diff" :key="i" class="diff">{{ d }}</span>
          <span v-if="v.diff.length === 0" class="diff same">未變更</span>
        </template>
      </div>
    </li>
  </ul>
</template>

<style scoped>
.changes {
  font-weight: 600;
  overflow-wrap: anywhere;
}
.totals {
  margin-top: 4px;
  font-size: var(--fs-body-sm);
  color: var(--text-muted);
}
.all {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 10px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--border);
}
.list {
  list-style: none;
  padding: 0;
  margin: 0;
}
/* 長清單以固定高度捲動；畫面外的列略過排版與繪製，1,000 列仍順暢 */
.scroll {
  max-height: 360px;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.row {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 8px 0;
  content-visibility: auto;
  contain-intrinsic-size: auto 48px;
}
.row + .row {
  border-top: 1px solid var(--border);
}
.box {
  margin-top: 3px;
  flex: none;
}
.body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.line {
  display: flex;
  align-items: baseline;
  gap: 8px;
}
.date {
  flex: none;
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
}
.what {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.amount {
  flex: none;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.meta {
  display: flex;
  flex-wrap: wrap;
  gap: 2px 8px;
  font-size: var(--fs-sm);
  color: var(--text-muted);
}
.reason {
  color: var(--danger);
}
.off .line {
  color: var(--text-muted);
}
.diff {
  font-size: var(--fs-body-sm);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.diff.same {
  font-weight: 400;
  color: var(--text-muted);
}
</style>
