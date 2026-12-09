<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { Food } from '../lib/diet'
import type { FoodRefValue } from '../lib/mealForm'
import { isImeKeyEvent } from '../lib/ime'
import { mentionDisplay, mentionQuery } from '../lib/mention'
import {
  caretOffset,
  ensureEndMarker,
  insertPlainText,
  linearText,
  mentionBeforeCaret,
  placeCaretAtEnd,
  renderMessage,
  replaceWithMention,
  serializeMessage,
} from '../lib/mentionDom'
import FoodSearchList from './FoodSearchList.vue'

// 對話輸入框：contenteditable，引用食品為不可編輯的行內節點；v-model 為序列化後的訊息字串（引用為標記）。
// 其餘屬性（例如 data-persisted）放在可編輯的元素上
defineOptions({ inheritAttrs: false })
const props = defineProps<{ modelValue: string; disabled?: boolean; placeholder?: string }>()
const emit = defineEmits<{ 'update:modelValue': [string] }>()

const el = ref<HTMLElement | null>(null)
const list = ref<InstanceType<typeof FoodSearchList> | null>(null)
const mention = ref<{ start: number; query: string } | null>(null)
// 輸入法組字中不觸發也不更新搜尋，Enter 交給輸入法
let composing = false

const open = computed(() => !!mention.value && !props.disabled)
const empty = computed(() => props.modelValue === '')

// 外部變更（還原草稿、送出後清空）才由字串重建；與目前節點序列化結果相同時不動，避免游標跳動
function sync(v: string) {
  const root = el.value
  if (!root || serializeMessage(root) === v) return
  renderMessage(root, v)
  mention.value = null
}
onMounted(() => el.value && renderMessage(el.value, props.modelValue))
watch(() => props.modelValue, sync)

function commit() {
  const root = el.value
  if (!root) return
  const v = serializeMessage(root)
  if (v !== props.modelValue) emit('update:modelValue', v)
}

function detect() {
  const root = el.value
  if (!root || composing) return
  const caret = caretOffset(root)
  mention.value = caret === null ? null : mentionQuery(linearText(root), caret)
}

function onInput() {
  if (el.value) ensureEndMarker(el.value)
  commit()
  detect()
}

function onCompositionEnd() {
  composing = false
  commit()
  detect()
}

function onKeydown(e: KeyboardEvent) {
  if (composing || isImeKeyEvent(e)) return
  if (props.disabled) {
    if (e.key === 'Enter') e.preventDefault()
    return
  }
  // 只放純文字：擋掉粗體、斜體、底線的快捷鍵（beforeinput 另外擋其他格式指令）
  if ((e.ctrlKey || e.metaKey) && ['b', 'i', 'u'].includes(e.key.toLowerCase())) {
    e.preventDefault()
    return
  }
  if (open.value) {
    switch (e.key) {
      case 'ArrowDown':
      case 'ArrowUp':
        // 沒有項目（例如搜尋中）時不攔截，方向鍵照常移動游標
        if (list.value?.move(e.key === 'ArrowDown' ? 1 : -1)) {
          e.preventDefault()
          return
        }
        break
      case 'Enter':
      case 'Tab':
        if (list.value?.pickCurrent()) {
          e.preventDefault()
          return
        }
        break
      case 'Escape':
        // 關閉清單、保留已打的文字；不讓外層一併處理
        e.preventDefault()
        e.stopPropagation()
        mention.value = null
        return
    }
  }
  const root = el.value
  if (!root) return
  if (e.key === 'Enter') {
    // 與原本的 textarea 相同：Enter 換行。自行插入 \n，不讓瀏覽器產生 <div>／<br> 結構
    e.preventDefault()
    if (insertPlainText(root, '\n')) onInput()
  } else if (e.key === 'Backspace') {
    // 游標在引用之後：整個引用刪除
    const m = mentionBeforeCaret(root)
    if (!m) return
    e.preventDefault()
    // 游標留在引用原本的位置（引用在最前面時就是開頭）
    const parent = m.parentNode!
    const at = [...parent.childNodes].indexOf(m)
    m.remove()
    const r = document.createRange()
    r.setStart(parent, at)
    window.getSelection()?.removeAllRanges()
    window.getSelection()?.addRange(r)
    onInput()
  }
}

// 游標移動（方向鍵、Home／End、點擊）後重新判斷是否仍在觸發範圍
function onKeyup(e: KeyboardEvent) {
  if (['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) detect()
}

// 格式指令（粗體、斜體、字色等）一律不套用
function onBeforeInput(e: InputEvent) {
  if (e.inputType.startsWith('format')) e.preventDefault()
}

// 在游標處插入純文字（貼上、拖放）
function insertTransfer(data: DataTransfer | null | undefined) {
  if (props.disabled || !el.value) return
  const text = (data?.getData('text/plain') ?? '').replace(/\r\n?/g, '\n')
  if (text && insertPlainText(el.value, text)) onInput()
}

// 貼上只取純文字
function onPaste(e: ClipboardEvent) {
  e.preventDefault()
  insertTransfer(e.clipboardData)
}

// 拖放只取純文字，放在放開的位置；瀏覽器不支援由座標取位置時放在目前游標處
function onDrop(e: DragEvent) {
  e.preventDefault()
  const root = el.value
  if (!root || props.disabled) return
  const at = dropRange(e.clientX, e.clientY)
  if (at && root.contains(at.startContainer)) {
    root.focus()
    window.getSelection()?.removeAllRanges()
    window.getSelection()?.addRange(at)
  }
  insertTransfer(e.dataTransfer)
}

function dropRange(x: number, y: number): Range | null {
  const d = document as Document & {
    caretPositionFromPoint?: (x: number, y: number) => { offsetNode: Node; offset: number } | null
    caretRangeFromPoint?: (x: number, y: number) => Range | null
  }
  const p = d.caretPositionFromPoint?.(x, y)
  if (p) {
    const r = document.createRange()
    r.setStart(p.offsetNode, p.offset)
    return r
  }
  return d.caretRangeFromPoint?.(x, y) ?? null
}

// 選取：把 @關鍵字 換成引用節點
function onPick(p: FoodRefValue & { food?: Food }) {
  const m = mention.value
  const root = el.value
  mention.value = null
  if (!m || !root || !p.id) return
  const end = m.start + 1 + m.query.length
  if (replaceWithMention(root, m.start, end, mentionDisplay(p.food ?? { name: p.name }), p.id)) commit()
}

function focus() {
  const root = el.value
  if (!root) return
  root.focus()
  placeCaretAtEnd(root)
}

defineExpose({ focus })
</script>

<template>
  <div class="mi">
    <FoodSearchList
      v-if="open"
      ref="list"
      class="pop"
      :query="mention!.query"
      :active="open"
      @pick="onPick"
      @close="mention = null"
    />
    <div
      ref="el"
      v-bind="$attrs"
      class="editor"
      :class="{ empty }"
      role="textbox"
      aria-multiline="true"
      aria-label="訊息"
      :aria-placeholder="placeholder"
      :aria-disabled="disabled ? 'true' : undefined"
      aria-autocomplete="list"
      :aria-controls="list?.listId ?? undefined"
      :aria-activedescendant="list?.activeId ?? undefined"
      :data-placeholder="placeholder"
      :contenteditable="disabled ? 'false' : 'true'"
      @beforeinput="onBeforeInput"
      @input="onInput"
      @keydown="onKeydown"
      @keyup="onKeyup"
      @click="detect"
      @blur="mention = null"
      @paste="onPaste"
      @drop="onDrop"
      @dragstart.prevent
      @compositionstart="composing = true"
      @compositionend="onCompositionEnd"
    />
  </div>
</template>

<style scoped>
/* 外框與原本的 textarea 相同（字級、最小與最大高度、內距、捲動） */
.mi {
  position: relative;
  flex: 1;
  min-width: 0;
}
/* 搜尋清單浮在輸入框上方，不佔版面 */
.pop {
  position: absolute;
  left: 0;
  right: 0;
  bottom: calc(100% + 4px);
  z-index: 20;
}
.editor {
  position: relative;
  box-sizing: border-box;
  min-height: var(--tap);
  max-height: 140px;
  overflow-y: auto;
  padding: 10px 14px;
  border: 1px solid var(--border-strong);
  border-radius: var(--radius-input);
  background: var(--bg);
  color: var(--text);
  font: inherit;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  outline: none;
}
.editor:focus-visible {
  border-color: var(--accent);
}
.editor[aria-disabled='true'] {
  background: var(--bg-subtle);
}
/* 提示字不佔位置，游標停在開頭 */
.editor.empty::before {
  content: attr(data-placeholder);
  position: absolute;
  top: 10px;
  left: 14px;
  color: var(--text-muted);
  pointer-events: none;
}
/* 輸入框背景不是強調色，引用以連結色加底線標示（使用者泡泡內則沿用文字色） */
.editor :deep(.mention) {
  color: var(--accent);
  text-decoration: underline;
  text-underline-offset: 3px;
}
</style>
