<script setup lang="ts">
import { ref } from 'vue'

// 首欄凍結、其餘欄可橫向捲動的表格；插槽放 <thead>／<tbody>
defineProps<{ label: string }>()

// 捲離最左側時，首欄右側顯示陰影
const scrolled = ref(false)
function onScroll(e: Event) {
  scrolled.value = (e.target as HTMLElement).scrollLeft > 0
}
</script>

<template>
  <div class="ft" :class="{ scrolled }" role="region" :aria-label="label" tabindex="0" @scroll.passive="onScroll">
    <table class="ft-table"><slot /></table>
  </div>
</template>

<style scoped>
.ft {
  /* 首欄寬度以 100cqi（表格可見寬度）計算，見 --ft-num-w */
  container-type: inline-size;
  overflow-x: auto;
  overscroll-behavior-x: contain;
}
.ft-table {
  /* 數值欄的最小寬度（含左右內距）；使用端以它計算首欄要讓出多少寬度 */
  --ft-num-w: calc(4.2em + 20px);
  border-collapse: separate;
  border-spacing: 0;
  width: max-content;
  min-width: 100%;
  font-size: var(--fs-body-sm);
}
/* 儲存格：高度由 td 決定（min-height 對 tr 無效），列間以細線分隔 */
.ft-table :slotted(th),
.ft-table :slotted(td) {
  height: 2.6em;
  padding: 0 10px;
  white-space: nowrap;
  text-align: right;
  border-bottom: 1px solid var(--border);
  background: var(--ft-row-bg, var(--bg));
}
.ft-table :slotted(th) {
  font-size: var(--fs-xs);
  font-weight: 600;
  color: var(--text-muted);
}
/* 首欄：凍結，背景不透明才不會透出捲動中的內容 */
.ft-table :slotted(.fz) {
  position: sticky;
  left: 0;
  z-index: 1;
  text-align: left;
}
.ft.scrolled :slotted(.fz) {
  box-shadow: 6px 0 6px -6px rgb(0 0 0 / 0.25);
}
.ft-table :slotted(.num) {
  min-width: calc(var(--ft-num-w) - 20px);
  font-variant-numeric: tabular-nums;
}
/* 熱量欄：每列都淡色底（class 權重高於通用 th/td 背景） */
.ft-table :slotted(.hot) {
  background: var(--accent-soft);
  font-weight: 700;
}
.ft-table :slotted(th.hot) {
  color: var(--accent);
}
/* 營養素標題：名稱與單位兩行 */
.ft-table :slotted(.nh) {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  line-height: 1.2;
}
.ft-table :slotted(.nu) {
  font-size: var(--fs-2xs);
  font-weight: 400;
}
</style>
