<script setup lang="ts">
import { computed } from 'vue'
import type { CardItem } from '../lib/items/events'
import Button from './Button.vue'

// 卡片上的一列：標籤、主要文字、右側數值、meta、差異行；點列展開完整欄位。
// toggleOnly（批次修改列）：點列切換勾選、不展開。disabled：忙碌時停用「修改這一項」與勾選，列仍可展開收合
const props = defineProps<{ item: CardItem; expanded: boolean; canEdit: boolean; toggleOnly?: boolean; disabled?: boolean }>()
const emit = defineEmits<{ toggle: []; edit: []; check: [value: boolean] }>()

const row = computed(() => props.item.row)
// 有欄位可看、或可修改（沒有欄位的設定 op）時才能展開；找不到原紀錄的列兩者皆無
const expandable = computed(() => !props.toggleOnly && (props.item.fields.length > 0 || props.canEdit))
// 新食品的勾選：草稿時可切換，已確認或已捨棄只顯示結果
const hasCheck = computed(() => !props.toggleOnly && row.value.checked !== undefined && !!row.value.checkLabel)

// 取出使用者要的勾選值並先把勾選框還原：畫面只跟著資料變，寫回失敗時勾選維持原狀
function takeChecked(ev: Event): boolean {
  const el = ev.target as HTMLInputElement
  const want = el.checked
  el.checked = !want
  return want
}
function onToggle(ev: Event) {
  takeChecked(ev)
  emit('toggle')
}
function onCheck(ev: Event) {
  emit('check', takeChecked(ev))
}
</script>

<template>
  <li class="item" :class="{ struck: row.struck, off: row.disabled, missing: row.missing }">
    <component
      :is="toggleOnly ? 'label' : expandable ? 'button' : 'div'"
      :type="expandable ? 'button' : undefined"
      class="line"
      :class="{ toggle: toggleOnly }"
      :aria-expanded="expandable ? expanded : undefined"
      @click="expandable && emit('toggle')"
    >
      <input
        v-if="toggleOnly"
        type="checkbox"
        class="box"
        :checked="!!row.checked"
        :disabled="disabled || row.disabled"
        :aria-label="row.main"
        @change="onToggle"
      />
      <span class="body">
        <span class="head">
          <span class="label">{{ row.label }}</span>
          <del v-if="row.struck" class="main">{{ row.main }}</del>
          <span v-else class="main">{{ row.main }}</span>
          <span v-if="row.amount" class="amount"><del v-if="row.amount.was" class="was">{{ row.amount.was }}</del>{{ row.amount.text }}</span>
        </span>
        <span v-if="row.meta.length" class="meta">
          <template v-for="(m, i) in row.meta" :key="i">
            <strong v-if="m.strong">{{ m.text }}</strong>
            <span v-else :class="m.tone">{{ m.text }}</span>
          </template>
        </span>
        <span v-for="(d, i) in row.diffs" :key="'d' + i" class="diff">{{ d.label }} <del>{{ d.from }}</del> → {{ d.to }}</span>
      </span>
    </component>
    <label v-if="hasCheck" class="check">
      <input type="checkbox" :checked="!!row.checked" :disabled="!item.editable || disabled" @change="onCheck" />
      <span>{{ row.checkLabel }}</span>
    </label>
    <div v-if="expandable && expanded" class="detail">
      <dl v-if="item.fields.length" class="fields">
        <template v-for="(f, i) in item.fields" :key="i">
          <dt>{{ f.label }}</dt>
          <dd>{{ f.text }}</dd>
        </template>
      </dl>
      <Button v-if="canEdit" variant="secondary" :disabled="disabled" @click="emit('edit')">修改這一項</Button>
    </div>
  </li>
</template>

<style scoped>
.item {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 8px 0;
}
.item + .item {
  border-top: 1px solid var(--border);
}
.line {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  width: 100%;
  padding: 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
}
button.line,
.toggle {
  cursor: pointer;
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
.head {
  display: flex;
  align-items: baseline;
  gap: 8px;
}
.label {
  flex: none;
  padding: 1px 8px;
  border-radius: var(--radius-tag);
  background: var(--bg-subtle);
  font-size: var(--fs-sm);
  font-weight: 600;
  color: var(--text-muted);
}
.main {
  flex: 1;
  min-width: 0;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.amount {
  flex: none;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.was {
  margin-right: 6px;
  font-weight: 400;
  color: var(--text-muted);
}
.meta {
  display: flex;
  flex-wrap: wrap;
  gap: 2px 8px;
  font-size: var(--fs-sm);
  color: var(--text-muted);
}
.meta strong {
  color: var(--text);
}
.meta .info {
  padding: 0 6px;
  border-radius: var(--radius-tag);
  background: var(--accent-soft);
  color: var(--accent-strong);
}
.meta .warn {
  padding: 0 6px;
  border-radius: var(--radius-tag);
  background: var(--warn-bg);
  color: var(--warn-text);
}
.diff {
  font-size: var(--fs-body-sm);
  overflow-wrap: anywhere;
}
.diff del {
  color: var(--text-muted);
}
.struck .body,
.off .body,
.missing .body {
  color: var(--text-muted);
}
.struck .amount {
  text-decoration: line-through;
}
.check {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: var(--tap);
  font-size: var(--fs-body-sm);
}
.check input {
  width: 20px;
  height: 20px;
}
.detail {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  padding: 4px 0 4px 8px;
}
.fields {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 2px 12px;
  margin: 0;
  font-size: var(--fs-body-sm);
}
.fields dt {
  color: var(--text-muted);
}
.fields dd {
  margin: 0;
  overflow-wrap: anywhere;
}
</style>
