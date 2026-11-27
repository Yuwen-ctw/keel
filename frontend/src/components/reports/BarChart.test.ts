import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import BarChart from './BarChart.vue'

const bars = [
  { key: 'a', label: '1', value: 10 },
  { key: 'b', label: '2', value: 30 },
  { key: 'c', label: '3', value: -5 },
]

describe('BarChart', () => {
  it('最高的正值標色，非正值高度為 0', () => {
    const w = mount(BarChart, { props: { bars } })
    const rects = w.findAll('rect.bar')
    expect(rects).toHaveLength(3)
    expect(rects.map((r) => r.classes('top'))).toEqual([false, true, false])
    expect(Number(rects[2].attributes('height'))).toBe(0)
    expect(Number(rects[1].attributes('height'))).toBeGreaterThan(Number(rects[0].attributes('height')))
  })

  it('全部非正值時沒有標色', () => {
    const w = mount(BarChart, { props: { bars: [{ key: 'a', label: '1', value: 0 }, { key: 'b', label: '2', value: -3 }] } })
    expect(w.findAll('rect.top')).toHaveLength(0)
  })

  it('點長條送出 pick', async () => {
    const w = mount(BarChart, { props: { bars } })
    await w.findAll('.hit')[0].trigger('click')
    expect(w.emitted('pick')![0]).toEqual(['a'])
  })
})
