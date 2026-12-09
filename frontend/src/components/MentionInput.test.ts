import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'

const searchMock = vi.fn()
vi.mock('../lib/diet', async (orig) => ({
  ...(await orig<typeof import('../lib/diet')>()),
  searchFoods: (...a: unknown[]) => searchMock(...a),
}))

import MentionInput from './MentionInput.vue'
import type { Food } from '../lib/diet'

const F12 = '11111111-2222-3333-4444-555555555555'
const F34 = '66666666-7777-8888-9999-aaaaaaaaaaaa'

const nut = (energy: string) => ({
  energy, protein: '1', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0',
})
const food = (over: Partial<Food> = {}): Food => ({
  id: F12, kind: 'food', owner: 'me', name: '無糖豆漿', aliases: '', category: '', description: '', brand: '統一',
  base_amount: '100', base_unit: 'ml', nutrients: nut('35'), source: 'user', looked_up_at: null,
  status: 'active', units: [], ingredients: [], ...over,
})

const settle = async () => {
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
}

// 受控掛載：每次 update:modelValue 都寫回 props，與父層 v-model 相同
function mountInput(props: Record<string, unknown> = {}) {
  const w: VueWrapper = mount(MentionInput, {
    props: {
      modelValue: '',
      ...props,
      'onUpdate:modelValue': (v: string) => w.setProps({ modelValue: v }),
    } as never,
    attachTo: document.body,
  })
  return w
}
const box = (w: VueWrapper) => w.find('[role="textbox"]').element as HTMLElement
const value = (w: VueWrapper) => (w.props() as { modelValue: string }).modelValue
const listbox = (w: VueWrapper) => w.find('[role="listbox"]')

// 游標放在輸入框最後（引用節點之後、結尾換行標記之前）
function caretEnd(el: HTMLElement) {
  el.focus()
  const r = document.createRange()
  const last = el.lastChild
  if (last && last.nodeName === 'BR') r.setStartBefore(last)
  else r.selectNodeContents(el), r.collapse(false)
  r.collapse(true)
  const s = window.getSelection()!
  s.removeAllRanges()
  s.addRange(r)
}

// 模擬瀏覽器原生打字：在游標處插入文字（游標在文字節點中就併入該節點），游標移到文字後，再發出 input 事件
function typeText(el: HTMLElement, text: string) {
  const s = window.getSelection()!
  if (s.rangeCount === 0) caretEnd(el)
  const r = s.getRangeAt(0)
  r.deleteContents()
  const node = r.startContainer
  if (node.nodeType === Node.TEXT_NODE) {
    const t = node as Text
    const at = r.startOffset
    t.insertData(at, text)
    r.setStart(t, at + text.length)
  } else {
    const t = document.createTextNode(text)
    r.insertNode(t)
    r.setStartAfter(t)
  }
  r.collapse(true)
  s.removeAllRanges()
  s.addRange(r)
  el.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: text }))
}

const key = (el: HTMLElement, k: string, init: KeyboardEventInit = {}) => {
  const e = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, ...init })
  el.dispatchEvent(e)
  return e
}

describe('MentionInput', () => {
  beforeEach(() => {
    searchMock.mockReset()
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
    document.body.innerHTML = ''
  })

  it('contenteditable 文字框與無障礙屬性', () => {
    const w = mountInput({ placeholder: '輸入訊息' })
    const el = box(w)
    expect(el.getAttribute('contenteditable')).toBe('true')
    expect(el.getAttribute('aria-multiline')).toBe('true')
    expect(el.getAttribute('aria-label')).toBe('訊息')
    expect(el.getAttribute('aria-placeholder')).toBe('輸入訊息')
  })

  it('清單開啟時以 aria-controls 指向清單、aria-activedescendant 指向目前項目', async () => {
    searchMock.mockResolvedValue({ foods: [food(), food({ id: F34, name: '無糖豆漿2' })], hasMore: false })
    const w = mountInput()
    const el = box(w)
    expect(el.hasAttribute('aria-controls')).toBe(false)
    caretEnd(el)
    typeText(el, '@豆漿')
    await settle()
    const options = w.findAll('[role="option"]').map((o) => o.element)
    expect(el.getAttribute('aria-controls')).toBe(listbox(w).element.id)
    expect(el.getAttribute('aria-activedescendant')).toBe(options[0].id)
    key(el, 'ArrowDown')
    await nextTick()
    expect(el.getAttribute('aria-activedescendant')).toBe(options[1].id)
    key(el, 'Escape')
    await flushPromises()
    expect(el.hasAttribute('aria-controls')).toBe(false)
    expect(el.hasAttribute('aria-activedescendant')).toBe(false)
  })

  it('@ opens list and pick inserts underlined node with trailing space', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    typeText(el, '早餐一杯@統一豆')
    await settle()
    expect(searchMock).toHaveBeenCalledWith('統一豆', expect.anything())
    expect(listbox(w).exists()).toBe(true)
    expect(value(w)).toBe('早餐一杯@統一豆')

    await w.find('[role="option"]').trigger('click')
    const span = el.querySelector('span.mention') as HTMLElement
    expect(span).not.toBeNull()
    expect(span.textContent).toBe('無糖豆漿 · 統一')
    expect(span.getAttribute('contenteditable')).toBe('false')
    expect(span.dataset.foodId).toBe(F12)
    expect(span.dataset.display).toBe('無糖豆漿 · 統一')
    // 引用後補一個空白，游標在空白之後
    expect(span.nextSibling?.textContent?.startsWith(' ')).toBe(true)
    const r = window.getSelection()!.getRangeAt(0)
    expect(r.collapsed).toBe(true)
    expect(r.startContainer).toBe(span.nextSibling)
    expect(r.startOffset).toBe(1)
    expect(value(w)).toBe(`早餐一杯[無糖豆漿 · 統一](food:${F12}) `)
    expect(listbox(w).exists()).toBe(false)
    // 顯示上看不到 UUID
    expect(el.textContent).not.toContain(F12)

    // 引用後繼續打字，序列化包含後續文字
    typeText(el, '跟一杯豆漿')
    await nextTick()
    expect(value(w)).toBe(`早餐一杯[無糖豆漿 · 統一](food:${F12}) 跟一杯豆漿`)
  })

  it('composition suppresses search', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    el.dispatchEvent(new CompositionEvent('compositionstart'))
    typeText(el, '@豆')
    typeText(el, '漿')
    await settle()
    expect(searchMock).not.toHaveBeenCalled()
    expect(listbox(w).exists()).toBe(false)
    el.dispatchEvent(new CompositionEvent('compositionend', { data: '豆漿' }))
    await settle()
    expect(searchMock).toHaveBeenCalledWith('豆漿', expect.anything())
    expect(listbox(w).exists()).toBe(true)
  })

  it('only @ no search', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    typeText(el, '早餐@')
    await settle()
    expect(searchMock).not.toHaveBeenCalled()
    expect(w.find('.fsl').exists()).toBe(false)
  })

  it('loading／empty／error', async () => {
    let resolve!: (v: unknown) => void
    searchMock.mockReturnValueOnce(new Promise((r) => (resolve = r)))
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    typeText(el, '@豆漿')
    await nextTick()
    expect(w.text()).toContain('搜尋中…')
    await vi.advanceTimersByTimeAsync(300)
    expect(w.text()).toContain('搜尋中…')
    resolve({ foods: [], hasMore: false })
    await flushPromises()
    expect(w.text()).toContain('無符合的食品')

    searchMock.mockRejectedValueOnce(new Error('連線失敗'))
    typeText(el, '粉')
    await settle()
    expect(w.text()).toContain('連線失敗')
    expect(w.findAll('button').some((b) => b.text() === '重試')).toBe(true)
  })

  it('鍵盤：↓ 移動、Enter 選取、Tab 選取、Esc 關閉並保留文字', async () => {
    searchMock.mockResolvedValue({ foods: [food({ id: F12, name: '豆漿A', brand: '' }), food({ id: F34, name: '豆漿B', brand: '', owner: 'tfda' })], hasMore: false })
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    typeText(el, '早餐@豆漿')
    await settle()
    expect(key(el, 'Escape').defaultPrevented).toBe(true)
    await nextTick()
    expect(listbox(w).exists()).toBe(false)
    expect(value(w)).toBe('早餐@豆漿')

    typeText(el, '粉')
    await settle()
    expect(listbox(w).exists()).toBe(true)
    key(el, 'ArrowDown')
    const enter = key(el, 'Enter')
    expect(enter.defaultPrevented).toBe(true)
    await nextTick()
    // 沒有品牌時顯示文字只有名稱
    expect(value(w)).toBe(`早餐[豆漿B](food:${F34}) `)

    typeText(el, '@豆')
    await settle()
    expect(key(el, 'Tab').defaultPrevented).toBe(true)
    await nextTick()
    expect(value(w)).toBe(`早餐[豆漿B](food:${F34}) [豆漿A](food:${F12}) `)
  })

  it('點外部（失去焦點）關閉清單', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    typeText(el, '@豆漿')
    await settle()
    expect(listbox(w).exists()).toBe(true)
    el.dispatchEvent(new FocusEvent('blur'))
    await nextTick()
    expect(listbox(w).exists()).toBe(false)
    expect(value(w)).toBe('@豆漿')
  })

  it('游標移出觸發範圍時關閉清單', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    typeText(el, '早餐@豆漿')
    await settle()
    expect(listbox(w).exists()).toBe(true)
    // 游標移到「早」之後
    const r = document.createRange()
    r.setStart(el.firstChild!, 1)
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(r)
    el.dispatchEvent(new KeyboardEvent('keyup', { key: 'ArrowLeft', bubbles: true }))
    await nextTick()
    expect(listbox(w).exists()).toBe(false)
  })

  it('清單開著但還沒有項目（搜尋中）：↑↓ 不攔截；Enter 與 FoodRefField 相同不選取，照輸入框原本的行為換行', async () => {
    searchMock.mockReturnValue(new Promise(() => {}))
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    typeText(el, '@豆漿')
    await settle()
    expect(w.text()).toContain('搜尋中…')
    expect(key(el, 'ArrowDown').defaultPrevented).toBe(false)
    expect(key(el, 'ArrowUp').defaultPrevented).toBe(false)
    key(el, 'Enter')
    await nextTick()
    expect(el.querySelector('span.mention')).toBeNull()
    expect(value(w)).toBe('@豆漿\n')
    // 游標換到新的一行，離開觸發範圍，清單關閉
    expect(w.find('.fsl').exists()).toBe(false)
  })

  it('引用在最前面時 Backspace 刪除引用，游標留在開頭', async () => {
    const w = mountInput({ modelValue: `[無糖豆漿 · 統一](food:${F12})跟` })
    const el = box(w)
    const span = el.querySelector('span.mention')!
    expect(span.previousSibling).toBeNull()
    el.focus()
    const r = document.createRange()
    r.setStart(span.nextSibling!, 0)
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(r)
    expect(key(el, 'Backspace').defaultPrevented).toBe(true)
    await nextTick()
    expect(value(w)).toBe('跟')
    const c = window.getSelection()!.getRangeAt(0)
    expect(c.collapsed).toBe(true)
    expect(c.startContainer).toBe(el)
    expect(c.startOffset).toBe(0)
    typeText(el, '早餐')
    await nextTick()
    expect(value(w)).toBe('早餐跟')
  })

  it('backspace deletes whole mention', async () => {
    const w = mountInput({ modelValue: `早餐[無糖豆漿 · 統一](food:${F12})跟` })
    const el = box(w)
    const span = el.querySelector('span.mention')!
    expect(span).not.toBeNull()
    // 游標在引用之後（下一個文字節點的開頭）
    el.focus()
    const r = document.createRange()
    r.setStart(span.nextSibling!, 0)
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(r)
    const e = key(el, 'Backspace')
    expect(e.defaultPrevented).toBe(true)
    await nextTick()
    expect(el.querySelector('span.mention')).toBeNull()
    expect(value(w)).toBe('早餐跟')

    // 游標位置以元素與子節點索引表示時（引用是最後一個內容節點）
    await w.setProps({ modelValue: `早餐[無糖豆漿 · 統一](food:${F12})` })
    const span2 = el.querySelector('span.mention')!
    const r2 = document.createRange()
    r2.setStartAfter(span2)
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(r2)
    expect(key(el, 'Backspace').defaultPrevented).toBe(true)
    await nextTick()
    expect(el.querySelector('span.mention')).toBeNull()
    expect(value(w)).toBe('早餐')
  })

  it('Backspace 不在引用之後時維持原生刪除', () => {
    const w = mountInput({ modelValue: `[無糖豆漿 · 統一](food:${F12}) 跟` })
    const el = box(w)
    caretEnd(el)
    expect(key(el, 'Backspace').defaultPrevented).toBe(false)
    expect(el.querySelector('span.mention')).not.toBeNull()
  })

  it('disabled while sending', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    typeText(el, '@豆漿')
    await settle()
    expect(listbox(w).exists()).toBe(true)
    await w.setProps({ disabled: true })
    expect(el.getAttribute('contenteditable')).toBe('false')
    expect(el.getAttribute('aria-disabled')).toBe('true')
    expect(listbox(w).exists()).toBe(false)
    // 停用時按鍵不選取也不插入換行
    expect(key(el, 'Enter').defaultPrevented).toBe(true)
    expect(value(w)).toBe('@豆漿')
    await w.setProps({ disabled: false })
    expect(el.getAttribute('contenteditable')).toBe('true')
    expect(el.getAttribute('aria-disabled')).toBeNull()
  })

  it('draft restore rebuilds nodes', async () => {
    const w = mountInput({ modelValue: `早餐[無糖豆漿 · 統一](food:${F12}) 和\n[豆漿B](food:${F34})` })
    const el = box(w)
    const spans = el.querySelectorAll('span.mention')
    expect([...spans].map((s) => s.textContent)).toEqual(['無糖豆漿 · 統一', '豆漿B'])
    expect(el.textContent).toBe('早餐無糖豆漿 · 統一 和\n豆漿B')
    // 外部換值（切換對話）時重建
    await w.setProps({ modelValue: '另一個對話' })
    expect(el.querySelector('span.mention')).toBeNull()
    expect(el.textContent).toBe('另一個對話')
    // 送出後清空
    await w.setProps({ modelValue: '' })
    expect(el.textContent).toBe('')
    // UUID 形狀不符的標記照一般文字
    await w.setProps({ modelValue: '[x](food:abc)' })
    expect(el.querySelector('span.mention')).toBeNull()
    expect(el.textContent).toBe('[x](food:abc)')
  })

  it('全部刪除後瀏覽器留下的 <br> 不算內容', async () => {
    const w = mountInput({ modelValue: '午餐' })
    const el = box(w)
    el.replaceChildren(document.createElement('br'))
    el.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'deleteContentBackward' }))
    await nextTick()
    expect(value(w)).toBe('')
    expect(el.classList.contains('empty')).toBe(true)
  })

  it('內部輸入不重建節點（游標不跳動）', async () => {
    const w = mountInput({ modelValue: '午餐' })
    const el = box(w)
    const text = el.firstChild
    caretEnd(el)
    typeText(el, ' 120')
    await nextTick()
    expect(value(w)).toBe('午餐 120')
    expect(el.firstChild).toBe(text)
  })

  it('paste plain text only', async () => {
    const w = mountInput({ modelValue: '午餐' })
    const el = box(w)
    caretEnd(el)
    const e = new Event('paste', { bubbles: true, cancelable: true })
    Object.defineProperty(e, 'clipboardData', {
      value: { getData: (t: string) => (t === 'text/plain' ? '一碗\r\n麵' : '<b>一碗</b><br>麵') },
    })
    el.dispatchEvent(e)
    expect(e.defaultPrevented).toBe(true)
    await nextTick()
    expect(el.querySelector('b')).toBeNull()
    expect(value(w)).toBe('午餐一碗\n麵')
    // 游標在貼上的文字之後
    typeText(el, '！')
    await nextTick()
    expect(value(w)).toBe('午餐一碗\n麵！')
  })

  it('enter during composition does not send or pick', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    typeText(el, '@豆漿')
    await settle()
    expect(listbox(w).exists()).toBe(true)
    el.dispatchEvent(new CompositionEvent('compositionstart'))
    const e = key(el, 'Enter', { isComposing: true })
    await nextTick()
    // 交給輸入法：不選取、不插入換行
    expect(e.defaultPrevented).toBe(false)
    expect(el.querySelector('span.mention')).toBeNull()
    expect(value(w)).toBe('@豆漿')
    // 組字結束後才恢復選取
    el.dispatchEvent(new CompositionEvent('compositionend'))
    await settle()
    key(el, 'Enter')
    await nextTick()
    expect(el.querySelector('span.mention')).not.toBeNull()
  })

  // Safari／WebKit：compositionend 先發出，確認組字的 Enter 隨後送出，isComposing 為 false、keyCode 為 229
  it('compositionend 之後的輸入法 Enter（keyCode 229）不選取', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    el.dispatchEvent(new CompositionEvent('compositionstart'))
    typeText(el, '@豆漿')
    el.dispatchEvent(new CompositionEvent('compositionend'))
    await settle()
    expect(listbox(w).exists()).toBe(true)
    const e = key(el, 'Enter', { keyCode: 229, isComposing: false })
    await nextTick()
    expect(e.defaultPrevented).toBe(false)
    expect(el.querySelector('span.mention')).toBeNull()
    expect(value(w)).toBe('@豆漿')
  })

  it('compositionend 之後的輸入法 Enter（keyCode 229）不插入換行', async () => {
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    el.dispatchEvent(new CompositionEvent('compositionstart'))
    typeText(el, '豆漿')
    el.dispatchEvent(new CompositionEvent('compositionend'))
    await nextTick()
    const e = key(el, 'Enter', { keyCode: 229, isComposing: false })
    await nextTick()
    expect(e.defaultPrevented).toBe(false)
    expect(value(w)).toBe('豆漿')
  })

  it('格式指令（粗體、斜體等）不套用', () => {
    const w = mountInput({ modelValue: '午餐' })
    const el = box(w)
    caretEnd(el)
    for (const inputType of ['formatBold', 'formatItalic', 'formatUnderline', 'formatFontColor']) {
      const e = new InputEvent('beforeinput', { inputType, bubbles: true, cancelable: true })
      el.dispatchEvent(e)
      expect(e.defaultPrevented).toBe(true)
    }
    for (const k of ['b', 'i', 'u']) {
      expect(key(el, k, { ctrlKey: true }).defaultPrevented).toBe(true)
      expect(key(el, k, { metaKey: true }).defaultPrevented).toBe(true)
    }
    // 一般輸入不攔截
    const t = new InputEvent('beforeinput', { inputType: 'insertText', data: 'a', bubbles: true, cancelable: true })
    el.dispatchEvent(t)
    expect(t.defaultPrevented).toBe(false)
    expect(key(el, 'b').defaultPrevented).toBe(false)
  })

  it('拖放只放入純文字', async () => {
    const w = mountInput({ modelValue: '午餐' })
    const el = box(w)
    caretEnd(el)
    const e = new Event('drop', { bubbles: true, cancelable: true })
    Object.defineProperty(e, 'dataTransfer', {
      value: { getData: (t: string) => (t === 'text/plain' ? '一碗麵' : '<b>一碗麵</b>') },
    })
    el.dispatchEvent(e)
    expect(e.defaultPrevented).toBe(true)
    await nextTick()
    expect(el.querySelector('b')).toBeNull()
    expect(value(w)).toBe('午餐一碗麵')
    // 輸入框內的拖曳（搬移文字）不啟動：放下時只能插入純文字，搬移會留下原文而變成複製
    const d = new Event('dragstart', { bubbles: true, cancelable: true })
    el.dispatchEvent(d)
    expect(d.defaultPrevented).toBe(true)
  })

  it('停用時拖放不放入內容', async () => {
    const w = mountInput({ modelValue: '午餐', disabled: true })
    const el = box(w)
    const e = new Event('drop', { bubbles: true, cancelable: true })
    Object.defineProperty(e, 'dataTransfer', { value: { getData: () => '一碗麵' } })
    el.dispatchEvent(e)
    expect(e.defaultPrevented).toBe(true)
    await nextTick()
    expect(value(w)).toBe('午餐')
  })

  it('瀏覽器產生的區塊元素：偵測 @ 與序列化同樣視為換行', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountInput()
    const el = box(w)
    // 例如「早餐」後瀏覽器另起 <div>@豆漿</div>
    const div = document.createElement('div')
    div.textContent = '@豆漿'
    el.replaceChildren(document.createTextNode('早餐'), div)
    el.focus()
    const r = document.createRange()
    r.setStart(div.firstChild!, 3)
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(r)
    el.dispatchEvent(new InputEvent('input', { bubbles: true }))
    await settle()
    expect(value(w)).toBe('早餐\n@豆漿')
    expect(searchMock).toHaveBeenCalledWith('豆漿', expect.anything())
    await w.find('[role="option"]').trigger('click')
    expect(value(w)).toBe(`早餐\n[無糖豆漿 · 統一](food:${F12}) `)

    // 區塊前沒有換行時，@ 不會與上一行的文字連成同一個關鍵字
    searchMock.mockClear()
    const div2 = document.createElement('div')
    div2.textContent = '豆漿'
    el.replaceChildren(document.createTextNode('早餐@'), div2)
    const r2 = document.createRange()
    r2.setStart(div2.firstChild!, 2)
    window.getSelection()!.removeAllRanges()
    window.getSelection()!.addRange(r2)
    el.dispatchEvent(new InputEvent('input', { bubbles: true }))
    await settle()
    expect(searchMock).not.toHaveBeenCalled()
    expect(w.find('.fsl').exists()).toBe(false)
  })

  it('v-model serializes to marker string', async () => {
    searchMock.mockResolvedValue({ foods: [food()], hasMore: false })
    const w = mountInput()
    const el = box(w)
    caretEnd(el)
    typeText(el, '早餐@統一')
    await settle()
    key(el, 'Enter')
    await nextTick()
    // 清單關閉時 Enter 與原本的 textarea 相同：換行
    const e = key(el, 'Enter')
    expect(e.defaultPrevented).toBe(true)
    typeText(el, '午餐')
    await nextTick()
    expect(value(w)).toBe(`早餐[無糖豆漿 · 統一](food:${F12}) \n午餐`)
  })

  it('focus() 把游標放在最後', async () => {
    const w = mountInput({ modelValue: '午餐' })
    const el = box(w)
    ;(w.vm as unknown as { focus(): void }).focus()
    expect(document.activeElement).toBe(el)
    typeText(el, ' 120')
    await nextTick()
    expect(value(w)).toBe('午餐 120')
  })
})
