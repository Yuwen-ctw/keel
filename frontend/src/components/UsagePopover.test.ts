import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import UsagePopover from './UsagePopover.vue'

describe('UsagePopover', () => {
  it('顯示模型名稱、呼叫次數與 token，不含金額', () => {
    const w = mount(UsagePopover, { props: { usage: { calls: 3, tokens: 12340, model: 'gemini-3.8-flash' } } })
    expect(w.text()).toContain('gemini-3.8-flash')
    expect(w.text()).toContain('3 次呼叫 · 12,340 tokens')
    expect(w.text()).not.toContain('US$')
  })
})
