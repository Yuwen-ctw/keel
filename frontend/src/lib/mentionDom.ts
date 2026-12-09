// 對話輸入框（contenteditable）的節點與訊息字串互轉、游標位置換算。
// 節點結構：文字節點（換行以 \n 保存，搭配 white-space: pre-wrap 顯示）、引用節點 span.mention、
// 結尾的 <br>（內容以換行結尾時讓最後一行有高度；不算內容）
import { parseMentions, serializeMention } from './mention'

export function isMentionNode(n: Node | null | undefined): n is HTMLElement {
  return !!n && n.nodeType === Node.ELEMENT_NODE && (n as HTMLElement).dataset.foodId !== undefined
}

// 結尾標記：輸入框最後一個子節點的 <br>。在區塊結尾的 <br> 不多佔一行，所以不算內容，
// 與畫面一致；也涵蓋瀏覽器在內容全刪時自行留下的 <br>
function isEndMarker(n: Node, root: Node): boolean {
  return n.nodeName === 'BR' && n.parentNode === root && n.nextSibling === null
}

export function mentionNode(display: string, foodId: string): HTMLSpanElement {
  const s = document.createElement('span')
  s.className = 'mention'
  s.setAttribute('contenteditable', 'false')
  s.dataset.foodId = foodId
  s.dataset.display = display
  s.textContent = display
  return s
}

// 結尾補上 <br>（已有就不動）
export function ensureEndMarker(root: HTMLElement) {
  const last = root.lastChild
  if (last && isEndMarker(last, root)) return
  root.appendChild(document.createElement('br'))
}

// 由訊息字串重建節點
export function renderMessage(root: HTMLElement, s: string) {
  root.replaceChildren(
    ...parseMentions(s).map((seg) => ('foodId' in seg ? mentionNode(seg.text, seg.foodId) : document.createTextNode(seg.text))),
  )
  ensureEndMarker(root)
}

const BLOCKS = new Set(['DIV', 'P', 'LI'])

// 節點序列化為訊息字串：引用換成標記，<br> 為換行；瀏覽器自行產生的區塊元素視為另起一行
export function serializeMessage(root: Node): string {
  let out = ''
  const walk = (n: Node) => {
    for (const c of n.childNodes) {
      if (c.nodeType === Node.TEXT_NODE) out += (c as Text).data
      else if (isMentionNode(c)) out += serializeMention(c.dataset.display ?? c.textContent ?? '', c.dataset.foodId!)
      else if (c.nodeName === 'BR') {
        if (!isEndMarker(c, root)) out += '\n'
      } else if (c.nodeType === Node.ELEMENT_NODE) {
        if (BLOCKS.has(c.nodeName) && out !== '' && !out.endsWith('\n')) out += '\n'
        walk(c)
      }
    }
  }
  walk(root)
  return out
}

// 偵測 @ 用的線性文字：引用節點算一個空白（@ 不會跨過引用，也看不到引用裡的文字），<br> 為換行。
// 走訪時記下每個文字節點在線性文字中的起點，供游標與位置互換
type Piece = { node: Node; start: number; len: number }
function pieces(root: HTMLElement): Piece[] {
  const out: Piece[] = []
  let pos = 0
  const walk = (n: Node) => {
    for (const c of n.childNodes) {
      if (c.nodeType === Node.TEXT_NODE) {
        out.push({ node: c, start: pos, len: (c as Text).length })
        pos += (c as Text).length
      } else if (isMentionNode(c) || (c.nodeName === 'BR' && !isEndMarker(c, root))) {
        out.push({ node: c, start: pos, len: 1 })
        pos += 1
      } else if (c.nodeType === Node.ELEMENT_NODE) walk(c)
    }
  }
  walk(root)
  return out
}

export function linearText(root: HTMLElement): string {
  return pieces(root)
    .map((p) => (p.node.nodeType === Node.TEXT_NODE ? (p.node as Text).data : isMentionNode(p.node) ? ' ' : '\n'))
    .join('')
}

// 目前選取範圍（收合且在輸入框內）；沒有時為 null
export function caretRange(root: HTMLElement): Range | null {
  const sel = window.getSelection()
  if (!sel || sel.rangeCount === 0) return null
  const r = sel.getRangeAt(0)
  if (!root.contains(r.startContainer)) return null
  return r
}

// 游標在線性文字中的位置
export function caretOffset(root: HTMLElement): number | null {
  const r = caretRange(root)
  if (!r || !r.collapsed) return null
  const ps = pieces(root)
  const { startContainer: c, startOffset: o } = r
  if (c.nodeType === Node.TEXT_NODE) {
    const p = ps.find((x) => x.node === c)
    if (p) return p.start + o
  }
  // 位置以元素與子節點索引表示（或落在引用節點內）：取起點在游標之前的最後一個片段的結尾
  const probe = document.createRange()
  probe.setStart(c, o)
  let pos = 0
  for (const p of ps) {
    if (probe.comparePoint(p.node, 0) >= 0) break
    pos = p.start + p.len
  }
  return pos
}

// 線性文字位置對應的文字節點位置（@ 與關鍵字都在文字節點中）；edge 為 'end' 時取位置落在節點結尾的那個
function textPoint(root: HTMLElement, pos: number, edge: 'start' | 'end'): [Text, number] | null {
  for (const p of pieces(root)) {
    if (p.node.nodeType !== Node.TEXT_NODE) continue
    const inside = edge === 'start' ? pos >= p.start && pos < p.start + p.len : pos > p.start && pos <= p.start + p.len
    if (inside) return [p.node as Text, pos - p.start]
  }
  return null
}

// 把游標設在 node 之後（收合）
export function placeCaretAfter(node: Node) {
  const r = document.createRange()
  r.setStartAfter(node)
  r.collapse(true)
  select(r)
}

function select(r: Range) {
  const sel = window.getSelection()
  if (!sel) return
  sel.removeAllRanges()
  sel.addRange(r)
}

// 游標放在最後（結尾標記之前）
export function placeCaretAtEnd(root: HTMLElement) {
  const r = document.createRange()
  const last = root.lastChild
  if (last && isEndMarker(last, root)) r.setStartBefore(last)
  else r.setStart(root, root.childNodes.length)
  r.collapse(true)
  select(r)
}

// 在收合的範圍處依序插入節點；位置在文字節點中時切開該節點，不留下空的文字節點
function insertAt(r: Range, nodes: Node[]) {
  const c = r.startContainer
  if (c.nodeType === Node.TEXT_NODE) {
    const head = c as Text
    const tail = head.splitText(r.startOffset)
    head.after(...nodes)
    if (head.length === 0) head.remove()
    if (tail.length === 0) tail.remove()
  } else {
    const ref = c.childNodes[r.startOffset] ?? null
    for (const n of nodes) c.insertBefore(n, ref)
  }
}

// 把線性文字 [from, to) 換成引用節點加一個空白，游標放在空白之後
export function replaceWithMention(root: HTMLElement, from: number, to: number, display: string, foodId: string): boolean {
  const a = textPoint(root, from, 'start')
  const b = textPoint(root, to, 'end')
  if (!a || !b) return false
  const r = document.createRange()
  r.setStart(a[0], a[1])
  r.setEnd(b[0], b[1])
  r.deleteContents()
  const space = document.createTextNode(' ')
  insertAt(r, [mentionNode(display, foodId), space])
  const c = document.createRange()
  c.setStart(space, 1)
  c.collapse(true)
  select(c)
  ensureEndMarker(root)
  return true
}

// 在游標處插入純文字（貼上、換行），取代選取範圍，游標移到文字之後
export function insertPlainText(root: HTMLElement, text: string): boolean {
  const r = caretRange(root)
  if (!r) return false
  r.deleteContents()
  const t = document.createTextNode(text)
  insertAt(r, [t])
  const c = document.createRange()
  c.setStart(t, t.length)
  c.collapse(true)
  select(c)
  ensureEndMarker(root)
  return true
}

// 游標緊接在引用節點之後時回傳該節點（略過中間的空文字節點）
export function mentionBeforeCaret(root: HTMLElement): HTMLElement | null {
  const r = caretRange(root)
  if (!r || !r.collapsed) return null
  let node: Node | null
  const c = r.startContainer
  if (c.nodeType === Node.TEXT_NODE) {
    if (r.startOffset > 0) return null
    node = c.previousSibling
  } else {
    node = c.childNodes[r.startOffset - 1] ?? null
  }
  while (node && node.nodeType === Node.TEXT_NODE && (node as Text).length === 0) node = node.previousSibling
  return isMentionNode(node) ? node : null
}
