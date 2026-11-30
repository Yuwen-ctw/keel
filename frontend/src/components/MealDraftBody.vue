<script setup lang="ts">
import Icon from './Icon.vue'
import { computed, reactive, ref, watch } from 'vue'
import { MEAL_TAG_LABEL, NUTRIENTS, draftEntryInput, formatNutrient, type MealComponent } from '../lib/diet'
import { timeTaipei } from '../lib/dates'
import type { DietAmendment, DietEntry, DietSnapshot, EventDoc } from '../lib/events'
import Button from './Button.vue'
import MealComponentsEditor from './MealComponentsEditor.vue'
import NutrientGrid from './NutrientGrid.vue'

// editableAmendments：修改提案各列的「修改」是否可按（忙碌時停用）
const props = defineProps<{ event: EventDoc; editable: boolean; editableAmendments?: boolean }>()
const emit = defineEmits<{ update: [payload: Record<string, unknown>]; 'edit-amendment': [index: number] }>()

const diet = computed(() => props.event.payload?.diet ?? {})
const entries = computed(() => diet.value.entries ?? [])
const newFoods = computed(() => diet.value.new_foods ?? [])
const isDraft = computed(() => props.event.status === 'draft')

const open = reactive<Record<number, boolean>>({})
// 替換待確認與焦點目標放在這裡：寫回後明細編輯器會重建
const reviewParts = reactive<Record<number, string[]>>({})
const focusParts = reactive<Record<number, string | null>>({})

function quantityText(e: { quantity?: string | null; unit?: string | null }): string {
  if (!e.quantity) return ''
  return `${e.quantity}${e.unit ? ' ' + e.unit : ''}`
}

// takeChecked 取出使用者要的勾選值，並先把勾選框還原：畫面只跟著資料變，儲存失敗時不會停在錯的狀態。
function takeChecked(ev: Event): boolean {
  const el = ev.target as HTMLInputElement
  const want = el.checked
  el.checked = !want
  return want
}

// 寫回整份草稿；有明細的紀錄去掉讀取時才有的紀錄營養與來源
function send(list: Partial<DietEntry>[], newFoodList = newFoods.value) {
  emit('update', { ...props.event.payload, diet: { ...diet.value, entries: list.map(draftEntryInput), new_foods: newFoodList } })
}

function toggleSave(i: number, save: boolean) {
  send(
    entries.value,
    newFoods.value.map((f, j) => (j === i ? { ...f, save } : f)),
  )
}

// 寫回結束（可再編輯）時重建明細編輯：寫回失敗、資料沒變時也回到伺服器的內容，畫面只跟著資料變
const rebuild = ref(0)
watch(
  () => props.editable,
  (v, old) => {
    if (v && !old) rebuild.value++
  },
)

function setComponents(i: number, components: MealComponent[]) {
  send(entries.value.map((e, j) => (j === i ? { ...e, components } : e)))
}

// 這次顯示期間取消引用的紀錄（以位置為鍵），記住原本的食品才能勾回；重新載入後就不再顯示勾選框。
// 另記品名與用餐時間：草稿被改寫而同位置換成別筆紀錄時不套用。
interface Unlinked {
  food_id: string
  food_name: string
  name: string
  eaten_at: string
}
const unlinked = reactive<Record<number, Unlinked>>({})

function memoryFor(e: DietEntry, i: number): Unlinked | null {
  const u = unlinked[i]
  if (!u || !isDraft.value || e.food_id || e.name !== u.name || e.eaten_at !== u.eaten_at) return null
  return u
}

function refName(e: DietEntry, i: number): string | null {
  if (!e.quantity || !e.unit) return null
  if (e.food_id) return e.food_name ?? ''
  return memoryFor(e, i)?.food_name ?? null
}

function toggleRef(i: number, on: boolean) {
  const list = entries.value.map((e, j) => {
    if (j !== i) return e
    if (on) {
      const u = memoryFor(e, i)
      if (!u) return e
      const { nutrients: _omit, ...rest } = e
      return { ...rest, food_id: u.food_id, food_name: u.food_name }
    }
    unlinked[i] = { food_id: e.food_id!, food_name: e.food_name ?? '', name: e.name, eaten_at: e.eaten_at }
    return { ...e, food_id: null, food_name: null }
  })
  send(list)
}

interface AmendRow {
  key: number
  name: string
  voided: boolean
  changes: string[]
  // 草稿且有目前內容時才能逐項修改；只剩一項且不能編輯（作廢或沒有預覽）時面板只能取消，不顯示
  editable: boolean
}

const FIELD_TEXT: { key: 'name' | 'meal_tag' | 'note'; label: string }[] = [
  { key: 'name', label: '品名' },
  { key: 'meal_tag', label: '餐別' },
  { key: 'note', label: '備註' },
]

function show(key: string, v: unknown): string {
  if (v === null || v === undefined || v === '') return '—'
  return key === 'meal_tag' ? (MEAL_TAG_LABEL[String(v)] ?? String(v)) : String(v)
}

// 明細的前後差異：同一食品（沒有食品時同名稱）依序配對；確認後的明細 id 會換新，不能用 id 配對
function componentDiff(before: MealComponent[], after: MealComponent[]): string[] {
  const key = (c: MealComponent) => (c.food_id ? `f:${c.food_id}` : `n:${c.name}`)
  const amount = (c: MealComponent) => `${c.quantity} ${c.unit}`
  const left = [...after]
  const out: string[] = []
  const removed: string[] = []
  for (const b of before) {
    const i = left.findIndex((x) => key(x) === key(b))
    if (i < 0) {
      removed.push(`移除 ${b.name}`)
      continue
    }
    const [x] = left.splice(i, 1)
    if (amount(b) !== amount(x)) out.push(`${x.name} ${amount(b)} → ${amount(x)}`)
  }
  return [...out, ...left.map((x) => `新增 ${x.name} ${amount(x)}`), ...removed]
}

function diff(a: DietAmendment): string[] {
  const before: DietSnapshot = (isDraft.value ? a.current : a.before) ?? {}
  const after: DietSnapshot = a.preview ?? {}
  const out: string[] = []
  for (const f of FIELD_TEXT) {
    if (before[f.key] !== after[f.key] && (before[f.key] || after[f.key]))
      out.push(`${f.label}：${show(f.key, before[f.key])} → ${show(f.key, after[f.key])}`)
  }
  const bq = quantityText(before)
  const aq = quantityText(after)
  if (bq !== aq) out.push(`份量：${bq || '—'} → ${aq || '—'}`)
  if (before.eaten_at && after.eaten_at && before.eaten_at !== after.eaten_at)
    out.push(`時間：${timeTaipei(before.eaten_at)} → ${timeTaipei(after.eaten_at)}`)
  if (before.components && after.components) out.push(...componentDiff(before.components, after.components))
  if (before.nutrients && after.nutrients) {
    for (const n of NUTRIENTS) {
      const b = formatNutrient(before.nutrients[n.key])
      const x = formatNutrient(after.nutrients[n.key])
      if (b !== x || n.key === 'energy') out.push(`${n.label}：${b} → ${x} ${n.unit}`)
    }
  }
  return out
}

const amendRows = computed<AmendRow[]>(() =>
  (diet.value.amendments ?? []).map((a, i, all) => {
    const snap = (isDraft.value ? a.current : a.before) ?? a.preview ?? {}
    return { key: i, name: snap.name ?? '飲食紀錄', voided: !!a.void, changes: a.void ? [] : diff(a), editable: isDraft.value && !!a.current && (all.length > 1 || (!a.void && !!a.preview)) }
  }),
)

function nutrientText(e: DietEntry, key: (typeof NUTRIENTS)[number]['key']): string {
  return formatNutrient(e.nutrients[key])
}
</script>

<template>
  <div class="meal">
    <ul v-if="entries.length" class="rows">
      <li v-for="(e, i) in entries" :key="i" class="entry" data-testid="meal-row">
        <button type="button" class="line" :aria-expanded="!!open[i]" @click="open[i] = !open[i]">
          <Icon v-if="!e.components?.length || refName(e, i) !== null" name="forward" size="sm" class="caret" :class="{ on: open[i] }" />
          <span class="time">{{ timeTaipei(e.eaten_at) }}</span>
          <span v-if="e.meal_tag" class="chip">{{ MEAL_TAG_LABEL[e.meal_tag] ?? e.meal_tag }}</span>
          <span class="name">{{ e.name }}</span>
          <span v-if="quantityText(e)" class="qty">{{ quantityText(e) }}</span>
          <span v-if="e.source === 'estimate'" class="chip est">估算</span>
          <span class="num">{{ nutrientText(e, 'energy') }} kcal</span>
          <span class="num">蛋白質 {{ nutrientText(e, 'protein') }} g</span>
        </button>
        <MealComponentsEditor
          v-if="e.components?.length"
          :key="rebuild"
          class="parts"
          :model-value="e.components"
          :entry-name="e.name"
          :disabled="!editable || !isDraft"
          :review-rows="reviewParts[i] ?? []"
          @update:review-rows="reviewParts[i] = $event"
          :focus-target="focusParts[i] ?? null"
          @update:focus-target="focusParts[i] = $event"
          @update:model-value="setComponents(i, $event)"
        />
        <NutrientGrid v-if="open[i] && !e.components?.length" :nutrients="e.nutrients" />
        <label v-if="open[i] && refName(e, i) !== null" class="food" data-testid="food-ref">
          <input
            type="checkbox"
            :checked="!!e.food_id"
            :disabled="!editable"
            @change="toggleRef(i, takeChecked($event))"
          />
          <span>引用：食品資料庫／{{ refName(e, i) }}</span>
        </label>
      </li>
    </ul>

    <section v-if="newFoods.length" class="foods">
      <p class="sub">加入食品資料庫</p>
      <label v-for="(f, i) in newFoods" :key="f.ref" class="food">
        <input
          type="checkbox"
          :checked="f.save"
          :disabled="!editable"
          @change="toggleSave(i, takeChecked($event))"
        />
        <span>{{ f.food.name }}<template v-if="f.food.brand"> · {{ f.food.brand }}</template></span>
      </label>
    </section>

    <ul v-if="amendRows.length" class="rows">
      <li v-for="r in amendRows" :key="r.key" class="entry">
        <div class="amend-head">
          <template v-if="r.voided">
            <span class="chip">作廢</span>
            <del class="name void grow">{{ r.name }}</del>
          </template>
          <span v-else class="name grow">{{ r.name }}</span>
          <Button v-if="r.editable" variant="secondary" :disabled="!editableAmendments" @click="emit('edit-amendment', r.key)">修改</Button>
        </div>
        <template v-if="!r.voided">
          <span v-for="(c, j) in r.changes" :key="j" class="change">{{ c }}</span>
        </template>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.rows {
  list-style: none;
  padding: 0;
  margin: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.entry {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.line {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 8px;
  width: 100%;
  min-height: var(--tap);
  padding: 0;
  border: 0;
  background: none;
  font: inherit;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.time {
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.name {
  font-weight: 600;
  overflow-wrap: anywhere;
}
.amend-head {
  display: flex;
  align-items: center;
  gap: 8px;
}
.grow {
  flex: 1;
  min-width: 0;
}
.void {
  color: var(--text-muted);
}
.qty,
.num {
  font-size: var(--fs-body-sm);
  color: var(--text-muted);
}
.chip {
  padding: 2px 10px;
  border-radius: var(--radius-tag);
  background: var(--bg-subtle);
  font-size: var(--fs-sm);
  color: var(--text-muted);
}
.chip.est {
  background: var(--warn-bg);
  color: var(--warn-text);
}
.caret {
  color: var(--text-muted);
  transition: transform 0.15s;
}
.caret.on {
  transform: rotate(90deg);
}
.parts {
  margin: 4px 0 4px 12px;
}
.change {
  font-size: var(--fs-body-sm);
  font-weight: 600;
  overflow-wrap: anywhere;
}
.foods {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.sub {
  margin: 0;
  font-size: var(--fs-sm);
  font-weight: 600;
  color: var(--text-muted);
}
.food {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: var(--tap);
}
.food input {
  width: 20px;
  height: 20px;
}
</style>
