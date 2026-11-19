<script lang="ts">
import { defineComponent, h, type VNode } from 'vue'

type Block =
  | { kind: 'p'; lines: string[] }
  | { kind: 'ul' | 'ol'; items: string[] }

const UL = /^- (.*)$/
const OL = /^\d+\. (.*)$/

function parse(text: string): Block[] {
  const blocks: Block[] = []
  let ended = false // 遇到空行後，下一行要開新區塊
  for (const raw of text.replace(/\r\n?/g, '\n').split('\n')) {
    const last: Block | undefined = blocks[blocks.length - 1]
    const ul = UL.exec(raw)
    const ol = ul ? null : OL.exec(raw)
    const item = (ul ?? ol)?.[1]
    if (item !== undefined) {
      const kind = ul ? 'ul' : 'ol'
      if (last && last.kind === kind && !ended) last.items.push(item)
      else blocks.push({ kind, items: [item] })
      ended = false
    } else if (raw.trim() === '') {
      ended = true
    } else if (last && last.kind === 'p' && !ended) {
      last.lines.push(raw)
      ended = false
    } else {
      blocks.push({ kind: 'p', lines: [raw] })
      ended = false
    }
  }
  return blocks
}

// 只辨識 **粗體**；其餘一律是文字節點（Vue 會做文字轉義，不會被當成 HTML）
function inline(s: string): (VNode | string)[] {
  const out: (VNode | string)[] = []
  const re = /\*\*(.+?)\*\*/g
  let last = 0
  let m: RegExpExecArray | null
  while ((m = re.exec(s))) {
    if (m.index > last) out.push(s.slice(last, m.index))
    out.push(h('strong', m[1]))
    last = m.index + m[0].length
  }
  if (last < s.length) out.push(s.slice(last))
  return out
}

export default defineComponent({
  name: 'RichText',
  props: { text: { type: String, required: true } },
  setup(props) {
    return () =>
      h(
        'div',
        { class: 'rich' },
        parse(props.text).map((b) => {
          if (b.kind === 'p') {
            const kids: (VNode | string)[] = []
            b.lines.forEach((l, i) => {
              if (i > 0) kids.push(h('br'))
              kids.push(...inline(l))
            })
            return h('p', kids)
          }
          return h(b.kind, b.items.map((it) => h('li', inline(it))))
        }),
      )
  },
})
</script>

<style scoped>
.rich {
  overflow-wrap: anywhere;
}
.rich :deep(p) {
  margin: 0;
}
.rich :deep(p + p),
.rich :deep(p + ul),
.rich :deep(p + ol),
.rich :deep(ul + p),
.rich :deep(ol + p),
.rich :deep(ul + ul),
.rich :deep(ol + ol),
.rich :deep(ul + ol),
.rich :deep(ol + ul) {
  margin-top: 8px;
}
.rich :deep(ul),
.rich :deep(ol) {
  margin: 0;
  padding-left: 20px;
}
</style>
