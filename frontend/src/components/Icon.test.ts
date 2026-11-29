import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import Icon from './Icon.vue'

describe('Icon', () => {
  it('預設 md，統一 viewBox 並隱藏於輔助技術', () => {
    const w = mount(Icon, { props: { name: 'menu' } })
    const svg = w.get('svg')
    expect(svg.attributes('viewBox')).toBe('0 0 24 24')
    expect(svg.attributes('aria-hidden')).toBe('true')
    expect(svg.attributes('stroke-width')).toBe('2')
    expect(svg.attributes('style')).toContain('width: var(--icon-md)')
    expect(svg.attributes('style')).toContain('height: var(--icon-md)')
    expect(w.findAll('path').length).toBeGreaterThan(0)
  })

  it('size 指定 sm、lg', () => {
    expect(mount(Icon, { props: { name: 'info', size: 'lg' } }).get('svg').attributes('style')).toContain('var(--icon-lg)')
    expect(mount(Icon, { props: { name: 'close', size: 'sm' } }).get('svg').attributes('style')).toContain('var(--icon-sm)')
  })
})
