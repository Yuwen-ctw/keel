import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import Sheet from './Sheet.vue'

describe('Sheet', () => {
  afterEach(() => {
    document.body.innerHTML = ''
    vi.restoreAllMocks()
  })

  function open() {
    return mount(Sheet, {
      props: { modelValue: true, title: '修改' },
      slots: { default: '<input id="a" /><button id="b">確定</button>' },
      attachTo: document.body,
    })
  }

  it('Esc 關閉', async () => {
    const w = open()
    await document.querySelector('.backdrop')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(w.emitted('update:modelValue')?.[0]).toEqual([false])
  })

  it('點背景關閉，點面板不關閉', async () => {
    const w = open()
    ;(document.querySelector('.panel') as HTMLElement).click()
    expect(w.emitted('update:modelValue')).toBeUndefined()
    ;(document.querySelector('[data-testid="sheet-backdrop"]') as HTMLElement).click()
    expect(w.emitted('update:modelValue')?.[0]).toEqual([false])
  })

  it('Tab 在最後一個元素時循環回第一個', async () => {
    open()
    await Promise.resolve()
    const items = document.querySelectorAll<HTMLElement>('.panel button, .panel input')
    const last = items[items.length - 1]
    last.focus()
    const ev = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true })
    last.dispatchEvent(ev)
    expect(ev.defaultPrevented).toBe(true)
    expect(document.activeElement).toBe(items[0])
  })

  it('fixed 時面板高度固定，預設不固定', () => {
    open()
    expect(document.querySelector('.panel')!.classList.contains('fixed')).toBe(false)
    document.body.innerHTML = ''
    mount(Sheet, { props: { modelValue: true, title: '報表', fixed: true }, attachTo: document.body })
    expect(document.querySelector('.panel')!.classList.contains('fixed')).toBe(true)
  })

  it('具有 dialog 角色與標題', () => {
    open()
    const d = document.querySelector('[role="dialog"]')!
    expect(d.getAttribute('aria-modal')).toBe('true')
    expect(d.getAttribute('aria-label')).toBe('修改')
  })

  describe('拉桿與下滑關閉', () => {
    let now = 0
    const panel = () => document.querySelector('.panel') as HTMLElement
    const shift = () => panel().style.transform
    function prep() {
      const w = open()
      now = 0
      vi.spyOn(performance, 'now').mockImplementation(() => now)
      vi.spyOn(panel(), 'getBoundingClientRect').mockReturnValue({ height: 400 } as DOMRect)
      return w
    }
    function fire(el: Element, type: string, y: number) {
      el.dispatchEvent(new MouseEvent(type, { clientY: y, bubbles: true, cancelable: true }))
    }
    // 依序經過 ys，每步經過 dt 毫秒，最後在最後一點放開
    function drag(el: Element, ys: number[], dt: number) {
      fire(el, 'pointerdown', ys[0])
      for (const y of ys.slice(1)) {
        now += dt
        fire(el, 'pointermove', y)
      }
      fire(el, 'pointerup', ys[ys.length - 1])
    }
    const unshifted = async () => {
      await nextTick()
      expect(['', 'translateY(0px)']).toContain(shift())
    }

    it('有拉桿，且不可聚焦', () => {
      prep()
      const h = document.querySelector('.panel .handle')
      expect(h).not.toBeNull()
      expect(h!.hasAttribute('tabindex')).toBe(false)
    })

    it('拉桿下拖超過面板高度 30% 關閉', () => {
      const w = prep()
      drag(document.querySelector('.handle')!, [0, 60, 130], 1000)
      expect(w.emitted('update:modelValue')?.[0]).toEqual([false])
    })

    it('下拖未達門檻彈回，輸入不變', async () => {
      const w = prep()
      const input = document.querySelector('#a') as HTMLInputElement
      input.value = 'x'
      const h = document.querySelector('.handle')!
      fire(h, 'pointerdown', 0)
      now += 1000
      fire(h, 'pointermove', 100)
      await nextTick()
      expect(shift()).toBe('translateY(100px)')
      now += 1000
      fire(h, 'pointerup', 100)
      expect(w.emitted('update:modelValue')).toBeUndefined()
      await unshifted()
      expect(input.value).toBe('x')
    })

    it('從標題列快速下滑關閉', () => {
      const w = prep()
      drag(document.querySelector('.title')!, [0, 40], 16)
      expect(w.emitted('update:modelValue')?.[0]).toEqual([false])
    })

    it('往上拖不位移', async () => {
      prep()
      const h = document.querySelector('.handle')!
      fire(h, 'pointerdown', 100)
      now += 100
      fire(h, 'pointermove', 20)
      await unshifted()
    })

    it('內容區不觸發拖拉', async () => {
      const w = prep()
      const input = document.querySelector('#a')!
      fire(input, 'pointerdown', 0)
      now += 1000
      fire(input, 'pointermove', 300)
      await unshifted()
      fire(input, 'pointerup', 300)
      expect(w.emitted('update:modelValue')).toBeUndefined()
    })

    it('點標題列的關閉按鈕仍關閉一次', () => {
      const w = prep()
      const c = document.querySelector('.close') as HTMLElement
      fire(c, 'pointerdown', 0)
      fire(c, 'pointerup', 0)
      c.click()
      expect(w.emitted('update:modelValue')).toEqual([[false]])
    })

    it('快速下拖後停住再放開，不關閉', () => {
      const w = prep()
      const h = document.querySelector('.handle')!
      fire(h, 'pointerdown', 0)
      now += 16
      fire(h, 'pointermove', 30)
      now += 500
      fire(h, 'pointerup', 30)
      expect(w.emitted('update:modelValue')).toBeUndefined()
    })

    it('慢慢下拖、放開前最後一筆跳動，不當成快速下滑', () => {
      const w = prep()
      const h = document.querySelector('.handle')!
      fire(h, 'pointerdown', 0)
      let y = 0
      for (let i = 0; i < 40; i++) {
        now += 16
        y += 1.6 // 0.1 px/ms
        fire(h, 'pointermove', y)
      }
      now += 8
      fire(h, 'pointermove', y + 6)
      fire(h, 'pointerup', y + 6)
      expect(w.emitted('update:modelValue')).toBeUndefined()
    })

    function fireWith(el: Element, type: string, y: number, extra: Record<string, unknown>) {
      const { button = 0, buttons = 0, ...rest } = extra as { button?: number; buttons?: number }
      const e = new MouseEvent(type, { clientY: y, button, buttons, bubbles: true, cancelable: true })
      for (const [k, v] of Object.entries(rest)) Object.defineProperty(e, k, { value: v })
      el.dispatchEvent(e)
    }

    it('右鍵不開始拖拉', async () => {
      prep()
      const h = document.querySelector('.handle')!
      fireWith(h, 'pointerdown', 0, { button: 2 })
      now += 1000
      fire(h, 'pointermove', 100)
      await unshifted()
    })

    it('非主要指標（第二根手指）不開始拖拉', async () => {
      prep()
      const h = document.querySelector('.handle')!
      fireWith(h, 'pointerdown', 0, { isPrimary: false })
      now += 1000
      fire(h, 'pointermove', 100)
      await unshifted()
    })

    it('失去指標捕捉時取消拖拉', async () => {
      prep()
      const h = document.querySelector('.handle')!
      fire(h, 'pointerdown', 0)
      now += 1000
      fire(h, 'pointermove', 50)
      fire(h, 'lostpointercapture', 50)
      now += 1000
      fire(h, 'pointermove', 100)
      await unshifted()
    })

    it('滑鼠在外面放開後回來移動（沒按鍵）視為取消', async () => {
      const w = prep()
      const h = document.querySelector('.handle')!
      fire(h, 'pointerdown', 0)
      now += 1000
      fireWith(h, 'pointermove', 200, { pointerType: 'mouse', buttons: 0 })
      await unshifted()
      fire(h, 'pointerup', 200)
      expect(w.emitted('update:modelValue')).toBeUndefined()
    })
  })
})
