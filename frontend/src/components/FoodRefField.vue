<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import type { Food } from '../lib/diet'
import { cachedFood, rememberFood } from '../lib/foodCache'
import { refFood, unrefFood, type FoodRefValue, type MealFormValue } from '../lib/mealForm'
import { mentionQuery } from '../lib/mention'
import Button from './Button.vue'
import FoodSearchList from './FoodSearchList.vue'
import FormField from './FormField.vue'
import Icon from './Icon.vue'

// 飲食紀錄的品名欄位：一般輸入為品名文字；輸入 @關鍵字 時搜尋食品，選取後引用該食品。
// 受控：不保存表單值，每次變更都送出新的 MealFormValue
const props = defineProps<{
  modelValue: MealFormValue
  newFoods?: { ref: string; name: string }[]
  hasComponents: boolean
  disabled?: boolean
  error?: string
}>()
const emit = defineEmits<{ 'update:modelValue': [MealFormValue] }>()

type Pick = FoodRefValue & { food?: Food }

const input = ref<HTMLInputElement | null>(null)
const list = ref<InstanceType<typeof FoodSearchList> | null>(null)
const mention = ref<{ start: number; query: string } | null>(null)
// 拆解紀錄改為引用時，確認前暫存的選取（name 為替換 @關鍵字 後的品名）
const pending = ref<{ pick: Pick; name: string } | null>(null)
// 輸入法組字中不觸發也不更新搜尋
let composing = false

const open = computed(() => !!mention.value && !props.disabled)

function detect() {
  const el = input.value
  if (!el || composing) return
  mention.value = mentionQuery(el.value, el.selectionStart ?? el.value.length)
}

function onInput(e: Event) {
  emit('update:modelValue', { ...props.modelValue, name: (e.target as HTMLInputElement).value })
  detect()
}

function onCompositionEnd() {
  composing = false
  detect()
}

function onKeydown(e: KeyboardEvent) {
  if (!open.value || composing || e.isComposing) return
  switch (e.key) {
    case 'ArrowDown':
    case 'ArrowUp':
      e.preventDefault()
      list.value?.move(e.key === 'ArrowDown' ? 1 : -1)
      break
    case 'Enter':
    case 'Tab':
      if (list.value?.pickCurrent()) e.preventDefault()
      break
    case 'Escape':
      // 關閉清單、保留已打的文字；不讓外層面板一併關閉
      e.preventDefault()
      e.stopPropagation()
      mention.value = null
      break
  }
}

// 游標移動（方向鍵、Home／End、點擊）後重新判斷是否仍在觸發範圍
function onKeyup(e: KeyboardEvent) {
  if (['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) detect()
}

function apply(p: Pick, name: string, caret: number) {
  if (p.food) rememberFood(p.food)
  emit('update:modelValue', refFood({ ...props.modelValue, name }, p, p.food))
  void nextTick(() => input.value?.setSelectionRange(caret, caret))
}

// 選取：@關鍵字 換成食品名稱；拆解紀錄先確認會移除明細
function onPick(p: Pick) {
  const m = mention.value
  if (!m) return
  const text = props.modelValue.name
  const name = text.slice(0, m.start) + p.name + text.slice(m.start + 1 + m.query.length)
  mention.value = null
  if (props.hasComponents) pending.value = { pick: p, name }
  else apply(p, name, m.start + p.name.length)
}

function confirmPending() {
  const p = pending.value
  pending.value = null
  if (p) apply(p.pick, p.name, p.name.length)
}

function unref() {
  emit('update:modelValue', unrefFood(props.modelValue))
}

// 晶片：名稱與來源以紀錄附的資料為準，沒有時用讀到的食品
const OWNER_LABEL: Record<string, string> = { me: '我的食品', tfda: '衛福部', new: '新食品' }
const chip = computed(() => {
  const f = props.modelValue.food
  if (!f) return null
  const loaded = f.id ? cachedFood(f.id) : undefined
  const newName = f.ref ? props.newFoods?.find((n) => n.ref === f.ref)?.name : undefined
  const name = f.name || loaded?.name || newName || '…'
  const owner = f.id && loaded ? loaded.owner : f.owner
  return `引用 ${name}（${OWNER_LABEL[owner] ?? ''}）`
})
</script>

<template>
  <div class="frf">
    <FormField label="品名" :error="error">
      <input
        ref="input"
        :value="modelValue.name"
        type="text"
        name="name"
        autocomplete="off"
        role="combobox"
        aria-autocomplete="list"
        :aria-expanded="open"
        :aria-invalid="!!error"
        :disabled="disabled"
        @input="onInput"
        @keydown="onKeydown"
        @keyup="onKeyup"
        @click="detect"
        @blur="mention = null"
        @compositionstart="composing = true"
        @compositionend="onCompositionEnd"
      />
    </FormField>
    <FoodSearchList
      v-if="open"
      ref="list"
      :query="mention!.query"
      :extra="newFoods"
      :active="open"
      @pick="onPick"
      @close="mention = null"
    />
    <div v-if="pending" class="confirm" role="alert">
      <span>改為引用食品會移除拆解明細</span>
      <span class="confirm-actions">
        <Button variant="secondary" @click="pending = null">取消</Button>
        <Button @click="confirmPending">確定</Button>
      </span>
    </div>
    <p v-if="chip" class="chip" data-testid="food-chip">
      <span class="chip-text">{{ chip }}</span>
      <button type="button" class="chip-x" aria-label="取消引用" :disabled="disabled" @click="unref">
        <Icon name="close" size="sm" />
      </button>
    </p>
  </div>
</template>

<style scoped>
.frf {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
input {
  min-height: var(--tap);
  padding: 0 12px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  background: var(--bg);
  color: var(--text);
  font: inherit;
}
input[aria-invalid='true'] {
  border-color: var(--danger);
}
input:disabled {
  background: var(--bg-subtle);
  color: var(--text-muted);
}
.confirm {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  border-radius: var(--radius-control);
  background: var(--warn-bg);
  color: var(--warn-text);
  font-size: var(--fs-body-sm);
}
.confirm-actions {
  display: flex;
  gap: 8px;
}
.chip {
  align-self: flex-start;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  margin: 0;
  padding: 2px 4px 2px 10px;
  border-radius: var(--radius-tag);
  background: var(--accent-soft);
  color: var(--accent-strong);
  font-size: var(--fs-body-sm);
}
.chip-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.chip-x {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 32px;
  min-height: 32px;
  padding: 0;
  border: 0;
  background: none;
  color: inherit;
  cursor: pointer;
}
.chip-x:disabled {
  color: var(--text-muted);
  cursor: default;
}
</style>
