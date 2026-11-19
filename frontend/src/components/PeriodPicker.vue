<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { todayTaipei, yearRange } from '../lib/dates'

export interface Range { from: string; to: string }
const props = defineProps<{ modelValue: Range }>()
const emit = defineEmits<{ 'update:modelValue': [Range] }>()

const today = todayTaipei()
type Preset = 'this' | 'last' | 'custom'
const same = (a: Range, b: Range) => a.from === b.from && a.to === b.to

// 狀態由 modelValue 推得，重新掛載後仍反映真實期間；
// 只有「自訂」需要旗標（自訂日期可能剛好等於今年／去年）
const customMode = ref(
  !same(props.modelValue, yearRange(today, 0)) && !same(props.modelValue, yearRange(today, -1)),
)
const preset = computed<Preset>(() => {
  if (customMode.value) return 'custom'
  return same(props.modelValue, yearRange(today, -1)) ? 'last' : 'this'
})
const customFrom = ref(props.modelValue.from)
const customTo = ref(props.modelValue.to)
const invalid = computed(
  () => preset.value === 'custom' && !!customFrom.value && !!customTo.value && customFrom.value > customTo.value,
)

function pick(p: Preset) {
  customMode.value = p === 'custom'
  if (p === 'this') emit('update:modelValue', yearRange(today, 0))
  else if (p === 'last') emit('update:modelValue', yearRange(today, -1))
  else applyCustom()
}
function applyCustom() {
  if (customFrom.value && customTo.value && customFrom.value <= customTo.value)
    emit('update:modelValue', { from: customFrom.value, to: customTo.value })
}
watch([customFrom, customTo], () => {
  if (customMode.value) applyCustom()
})
const options: { key: Preset; label: string }[] = [
  { key: 'this', label: '今年' },
  { key: 'last', label: '去年' },
  { key: 'custom', label: '自訂' },
]
</script>

<template>
  <div class="picker">
    <div class="chips" role="group" aria-label="期間">
      <button
        v-for="o in options"
        :key="o.key"
        type="button"
        class="chip tap"
        :aria-pressed="preset === o.key"
        @click="pick(o.key)"
      >{{ o.label }}</button>
    </div>
    <div v-if="preset === 'custom'" class="custom">
      <input v-model="customFrom" type="date" aria-label="起日" />
      <span>至</span>
      <input v-model="customTo" type="date" aria-label="迄日" />
    </div>
    <p v-if="invalid" class="err" role="alert">開始日不可晚於結束日</p>
  </div>
</template>

<style scoped>
.picker { display: flex; flex-direction: column; gap: 8px; }
.chips { display: flex; gap: 8px; }
.tap { min-height: var(--tap); min-width: var(--tap); }
.chip {
  padding: 0 16px;
  border: 1px solid var(--border-strong); border-radius: var(--radius-pill);
  background: var(--bg); color: var(--text); font: inherit; font-size: 14px;
}
.chip[aria-pressed='true'] { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
.custom { display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--text-muted); flex-wrap: wrap; }
.custom input { min-height: var(--tap); }
.err { margin: 0; color: var(--danger); font-size: 13px; }
</style>
