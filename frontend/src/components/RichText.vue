<script setup lang="ts">
import { computed } from 'vue'
import MarkdownIt from 'markdown-it'

// AI 回覆以 Markdown 顯示。安全性：
// - html: false：原始 HTML 一律轉義成文字
// - 停用連結、圖片與自動連結：系統提示也禁止輸出外部網址，這裡再擋一次，原文以文字顯示
// 因此輸出只會有 markdown-it 自己產生的排版標籤，可以安全地用 v-html。
const md = new MarkdownIt({ html: false, linkify: false, typographer: false, breaks: true }).disable([
  'link',
  'image',
  'autolink',
])

const props = defineProps<{ text: string }>()
const html = computed(() => md.render(props.text))
</script>

<template>
  <div class="rich" v-html="html" />
</template>

<style scoped>
.rich {
  overflow-wrap: anywhere;
}
.rich > :deep(:first-child) {
  margin-top: 0;
}
.rich > :deep(:last-child) {
  margin-bottom: 0;
}
.rich :deep(p),
.rich :deep(ul),
.rich :deep(ol),
.rich :deep(pre),
.rich :deep(table),
.rich :deep(blockquote) {
  margin: 8px 0;
}
.rich :deep(ul),
.rich :deep(ol) {
  padding-left: 20px;
}
.rich :deep(li + li) {
  margin-top: 2px;
}
.rich :deep(h1),
.rich :deep(h2),
.rich :deep(h3),
.rich :deep(h4),
.rich :deep(h5),
.rich :deep(h6) {
  margin: 12px 0 4px;
  font-size: 1em;
  font-weight: 700;
  line-height: 1.4;
}
.rich :deep(h1),
.rich :deep(h2) {
  font-size: 1.1em;
}
.rich :deep(code) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.9em;
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--bg);
  border: 1px solid var(--border);
}
.rich :deep(pre) {
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--bg);
  border: 1px solid var(--border);
  overflow-x: auto;
}
.rich :deep(pre code) {
  padding: 0;
  background: none;
  border: 0;
  overflow-wrap: normal;
}
.rich :deep(table) {
  display: block;
  max-width: 100%;
  overflow-x: auto;
  border-collapse: collapse;
  font-variant-numeric: tabular-nums;
}
.rich :deep(th),
.rich :deep(td) {
  padding: 4px 8px;
  border-bottom: 1px solid var(--border-strong);
  white-space: nowrap;
  text-align: left;
}
.rich :deep(th) {
  font-weight: 700;
}
.rich :deep(blockquote) {
  padding-left: 10px;
  border-left: 3px solid var(--border-strong);
  color: var(--text-muted);
}
.rich :deep(hr) {
  margin: 12px 0;
  border: 0;
  border-top: 1px solid var(--border-strong);
}
</style>
