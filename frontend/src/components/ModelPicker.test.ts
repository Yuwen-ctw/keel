import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import ModelPicker from './ModelPicker.vue'

describe('ModelPicker', () => {
  afterEach(() => {
    document.body.innerHTML = ''
  })

  function make() {
    return mount(ModelPicker, {
      props: { modelValue: true, models: ['a', 'b'], current: 'b' },
      attachTo: document.body,
    })
  }

  it('列出模型，目前模型帶 ✓ 與 aria-checked，不顯示額外說明', () => {
    make()
    expect(document.querySelector('[role="dialog"]')?.getAttribute('aria-label')).toBe('選擇模型')
    const rows = Array.from(document.querySelectorAll<HTMLElement>('[role="radio"]'))
    expect(rows.map((r) => r.textContent?.replace('✓', '').trim())).toEqual(['a', 'b'])
    expect(rows[0].getAttribute('aria-checked')).toBe('false')
    expect(rows[1].getAttribute('aria-checked')).toBe('true')
    expect(rows[1].textContent).toContain('✓')
    expect(rows[0].textContent).not.toContain('✓')
    expect(document.body.textContent).not.toContain('只影響這個對話')
  })

  it('點另一個模型 emit select 並關閉', () => {
    const w = make()
    document.querySelectorAll<HTMLElement>('[role="radio"]')[0].click()
    expect(w.emitted('select')?.[0]).toEqual(['a'])
    expect(w.emitted('update:modelValue')?.[0]).toEqual([false])
  })
})
