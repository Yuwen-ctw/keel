import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import Sparkline from './Sparkline.vue'

describe('Sparkline', () => {
  it('3 點：polyline 有 3 個座標，aria-label 含起訖值', () => {
    const w = mount(Sparkline, {
      props: {
        points: [
          { date: '2026-01-01', value: '100000' },
          { date: '2026-06-01', value: '150000' },
          { date: '2026-11-19', value: '192800' },
        ],
      },
    })
    const pts = w.get('polyline').attributes('points')!.trim().split(/\s+/)
    expect(pts).toHaveLength(3)
    const label = w.get('svg').attributes('aria-label')!
    expect(w.get('svg').attributes('role')).toBe('img')
    expect(label).toContain('NT$100,000')
    expect(label).toContain('NT$192,800')
  })

  it('1 點：不渲染 svg', () => {
    const w = mount(Sparkline, { props: { points: [{ date: '2026-11-19', value: '1' }] } })
    expect(w.find('svg').exists()).toBe(false)
  })

  it('所有值相同：畫水平線不出現 NaN', () => {
    const w = mount(Sparkline, {
      props: { points: [{ date: 'a', value: '5' }, { date: 'b', value: '5' }] },
    })
    expect(w.get('polyline').attributes('points')).not.toContain('NaN')
  })
})
