import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import FrozenTable from './FrozenTable.vue'

describe('FrozenTable', () => {
  it('渲染插槽內的表格，未捲動時沒有 scrolled', () => {
    const w = mount(FrozenTable, {
      props: { label: '明細' },
      slots: { default: '<tbody><tr><td class="fz">a</td></tr></tbody>' },
    })
    expect(w.find('table td.fz').text()).toBe('a')
    expect(w.find('.ft').classes()).not.toContain('scrolled')
    expect(w.find('.ft').attributes('aria-label')).toBe('明細')
  })

  it('捲動離開最左側加 scrolled，回到 0 移除', async () => {
    const w = mount(FrozenTable, {
      props: { label: '明細' },
      slots: { default: '<tbody><tr><td class="fz">a</td></tr></tbody>' },
    })
    const el = w.find('.ft').element as HTMLElement
    el.scrollLeft = 30
    await w.find('.ft').trigger('scroll')
    expect(w.find('.ft').classes()).toContain('scrolled')
    el.scrollLeft = 0
    await w.find('.ft').trigger('scroll')
    expect(w.find('.ft').classes()).not.toContain('scrolled')
  })
})
