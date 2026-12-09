<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onDeactivated, ref, toRaw, watch, type CSSProperties } from 'vue'
import type { Food } from '../lib/diet'
import { cachedFood, rememberFood } from '../lib/foodCache'
import { isImeKeyEvent } from '../lib/ime'
import { refFood, unrefFood, type FoodRefValue, type MealFormValue, type NewFoodOption } from '../lib/mealForm'
import { mentionQuery } from '../lib/mention'
import Button from './Button.vue'
import FoodSearchList from './FoodSearchList.vue'
import type { OriginalMark } from './fields/useFieldModel'
import Icon from './Icon.vue'
import ItemField from './ItemField.vue'

// 飲食紀錄的品名欄位：一般輸入為品名文字；輸入 @關鍵字 時搜尋食品，選取後引用該食品。
// 受控：不保存表單值，每次變更都送出新的 MealFormValue
const props = defineProps<{
  modelValue: MealFormValue
  newFoods?: NewFoodOption[]
  hasComponents: boolean
  disabled?: boolean
  error?: string
  // 品名與原值的比對（由欄位區計算）
  original?: OriginalMark
}>()
// invalid：有待確認的選取（改為引用會移除明細）時為 true，確認或取消前不能儲存
const emit = defineEmits<{ 'update:modelValue': [MealFormValue]; restore: []; invalid: [boolean] }>()

type Pick = FoodRefValue & { food?: Food }

const input = ref<HTMLInputElement | null>(null)
const list = ref<InstanceType<typeof FoodSearchList> | null>(null)
const mention = ref<{ start: number; query: string } | null>(null)
// 拆解紀錄改為引用時，確認前暫存的選取
const pending = ref<Pick | null>(null)
watch(
  () => pending.value !== null,
  (v) => emit('invalid', v),
)
// 輸入法組字中不觸發也不更新搜尋
let composing = false

// 外部換了值（例如彈窗切換項目、實例重用）時，搜尋清單與待確認的選取都屬於前一個值，一併清除
let lastEmitted: MealFormValue | null = null
watch(
  () => props.modelValue,
  (v) => {
    if (toRaw(v) === toRaw(lastEmitted)) return
    mention.value = null
    pending.value = null
  },
)
function update(v: MealFormValue) {
  lastEmitted = v
  emit('update:modelValue', v)
}

const open = computed(() => !!mention.value && !props.disabled)

// 清單以 fixed 定位浮在品名欄上方：放在可捲動的容器（例如修改彈窗的內容區）裡也不會被裁掉。
// 開啟時與捲動、視窗大小改變時依品名欄的位置重算；高度不超過品名欄上方的可用空間
const anchor = ref<HTMLElement | null>(null)
const popStyle = ref<CSSProperties>({})
function place() {
  const r = anchor.value?.getBoundingClientRect()
  if (!r) return
  popStyle.value = {
    position: 'fixed',
    left: `${r.left}px`,
    width: `${r.width}px`,
    bottom: `${window.innerHeight - r.top + 4}px`,
    maxHeight: `${Math.max(0, r.top - 8)}px`,
  }
}
function listen(on: boolean) {
  if (on) {
    window.addEventListener('scroll', place, true)
    window.addEventListener('resize', place)
  } else {
    window.removeEventListener('scroll', place, true)
    window.removeEventListener('resize', place)
  }
}
watch(open, (o) => {
  if (o) place()
  listen(o)
})
onBeforeUnmount(() => listen(false))
// 被保留的表單切到背景（彈窗切換項目）：搜尋清單關閉；待確認的選取保留，切回時仍在
onDeactivated(() => (mention.value = null))

function detect() {
  const el = input.value
  if (!el || composing) return
  mention.value = mentionQuery(el.value, el.selectionStart ?? el.value.length)
}

function onInput(e: Event) {
  update({ ...props.modelValue, name: (e.target as HTMLInputElement).value })
  detect()
}

function onCompositionEnd() {
  composing = false
  detect()
}

function onKeydown(e: KeyboardEvent) {
  if (!open.value || composing || isImeKeyEvent(e)) return
  switch (e.key) {
    case 'ArrowDown':
    case 'ArrowUp':
      if (list.value?.move(e.key === 'ArrowDown' ? 1 : -1)) e.preventDefault()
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

// 套用引用：品名改為食品名稱（之後仍可修改），游標放在品名最後
function apply(p: Pick) {
  if (p.food && p.id) rememberFood(p.food)
  update(refFood({ ...props.modelValue, name: p.name }, p, p.food))
  void nextTick(() => input.value?.setSelectionRange(p.name.length, p.name.length))
}

// 選取：拆解紀錄先確認會移除明細
function onPick(p: Pick) {
  if (!mention.value) return
  mention.value = null
  if (props.hasComponents) pending.value = p
  else apply(p)
}

function confirmPending() {
  const p = pending.value
  pending.value = null
  if (p) apply(p)
}

function unref() {
  update(unrefFood(props.modelValue))
}

// 晶片：名稱與來源以紀錄附的資料為準，沒有時用讀到的食品；來源未知時不顯示
const OWNER_LABEL: Record<string, string> = { me: '我的食品', tfda: '衛福部', new: '新食品' }
const chip = computed(() => {
  const f = props.modelValue.food
  if (!f) return null
  const loaded = f.id ? cachedFood(f.id) : undefined
  const newName = f.ref ? props.newFoods?.find((n) => n.ref === f.ref)?.name : undefined
  const name = f.name || loaded?.name || newName || '…'
  const owner = f.id && loaded ? loaded.owner : f.owner
  const label = owner ? OWNER_LABEL[owner] : undefined
  return label ? `引用 ${name}（${label}）` : `引用 ${name}`
})
</script>

<template>
  <div class="frf">
    <div ref="anchor" class="anchor">
      <ItemField label="品名" :error="error" :original="original" :disabled="disabled" @restore="emit('restore')">
        <input
          ref="input"
          :value="modelValue.name"
          type="text"
          name="name"
          autocomplete="off"
          role="combobox"
          aria-autocomplete="list"
          :aria-expanded="open"
          :aria-controls="list?.listId ?? undefined"
          :aria-activedescendant="list?.activeId ?? undefined"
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
      </ItemField>
      <FoodSearchList
        v-if="open"
        ref="list"
        class="pop"
        :style="popStyle"
        :query="mention!.query"
        :extra="newFoods"
        :active="open"
        @pick="onPick"
        @close="mention = null"
      />
    </div>
    <div v-if="pending" class="confirm" role="alert">
      <span>改為引用食品會移除拆解明細</span>
      <span class="confirm-actions">
        <Button variant="secondary" :disabled="disabled" @click="pending = null">取消</Button>
        <Button :disabled="disabled" @click="confirmPending">確定</Button>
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
/* 搜尋清單浮在品名欄上方，不佔版面；位置以 fixed 計算（見 place），不被捲動容器裁掉 */
.anchor {
  position: relative;
}
.pop {
  z-index: 200;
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
