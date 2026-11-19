import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import Sheet from './Sheet.vue'

describe('Sheet', () => {
  afterEach(() => {
    document.body.innerHTML = ''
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

  it('具有 dialog 角色與標題', () => {
    open()
    const d = document.querySelector('[role="dialog"]')!
    expect(d.getAttribute('aria-modal')).toBe('true')
    expect(d.getAttribute('aria-label')).toBe('修改')
  })
})
