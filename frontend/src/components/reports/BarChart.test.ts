import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import BarChart, { type Bar } from './BarChart.vue'

const bars: Bar[] = [
  { key: 'a', label: '1', value: 10 },
  { key: 'b', label: '2', value: 30 },
  { key: 'c', label: '3', value: -5 },
]
const mountChart = (b: Bar[], selected: string | null = null) => mount(BarChart, { props: { bars: b, selected } })

describe('BarChart', () => {
  it('Y 軸三條刻度：0 為實線，一半與上限為虛線', () => {
    const w = mountChart([{ key: 'a', label: '1', value: 1280 }])
    expect(w.findAll('.ytick').map((t) => t.text())).toEqual(['0', '750', '1,500'])
    const grid = w.findAll('line.grid')
    expect(grid).toHaveLength(3)
    expect(grid.map((g) => g.attributes('stroke-dasharray') !== undefined)).toEqual([false, true, true])
  })

  it('最大值小於等於 0 時只畫 0 線', () => {
    const w = mountChart([{ key: 'a', label: '1', value: 0 }, { key: 'b', label: '2', value: -3 }])
    expect(w.findAll('.ytick').map((t) => t.text())).toEqual(['0'])
    expect(w.findAll('line.grid')).toHaveLength(1)
  })

  it('長條高度依上限換算：等於上限的長條為滿高', () => {
    const w = mountChart([{ key: 'a', label: '1', value: 1500 }, { key: 'b', label: '2', value: 750 }])
    const [full, half] = w.findAll('rect.bar').map((r) => Number(r.attributes('height')))
    expect(half).toBeCloseTo(full / 2)
  })

  it('選取的長條為主色，沒有額外底色', () => {
    const w = mountChart(bars, 'b')
    expect(w.findAll('rect.bar').map((r) => r.classes('on'))).toEqual([false, true, false])
    expect(w.findAll('rect.sel')).toHaveLength(0)
  })

  it('整段時全部長條為主色', () => {
    const w = mountChart(bars, null)
    expect(w.findAll('rect.bar').map((r) => r.classes('on'))).toEqual([true, true, true])
  })

  it('選取的長條一定顯示 X 刻度並加粗', () => {
    const many = Array.from({ length: 31 }, (_, i) => ({ key: `d${i + 1}`, label: String(i + 1), value: i }))
    const w = mountChart(many, 'd3')
    const ticks = w.findAll('text.tick')
    const t3 = ticks.find((t) => t.text() === '3')
    expect(t3).toBeDefined()
    expect(t3!.classes('on')).toBe(true)
    expect(ticks.find((t) => t.text() === '4')).toBeUndefined()
  })

  it('長條是按鈕，標示期間、金額與是否選取', () => {
    const w = mountChart(bars, 'b')
    const hits = w.findAll('.hit')
    expect(hits[1].attributes('role')).toBe('button')
    expect(hits[1].attributes('tabindex')).toBe('0')
    expect(hits[1].attributes('aria-label')).toBe('2 30')
    expect(hits.map((h) => h.attributes('aria-pressed'))).toEqual(['false', 'true', 'false'])
  })

  it('非正值高度為 0，仍可點選與按 Enter', async () => {
    const w = mountChart(bars, 'b')
    expect(Number(w.findAll('rect.bar')[2].attributes('height'))).toBe(0)
    await w.findAll('.hit')[2].trigger('click')
    await w.findAll('.hit')[2].trigger('keydown', { key: 'Enter' })
    expect(w.emitted('pick')).toEqual([['c'], ['c']])
  })

  it('Space 鍵也能選取', async () => {
    const w = mountChart(bars, 'b')
    await w.findAll('.hit')[0].trigger('keydown', { key: ' ' })
    expect(w.emitted('pick')).toEqual([['a']])
  })

  it('選取的刻度強制顯示時，隱藏相鄰的一般刻度', () => {
    const many = Array.from({ length: 31 }, (_, i) => ({ key: `d${i + 1}`, label: String(i + 1), value: i }))
    const texts = mountChart(many, 'd14').findAll('text.tick').map((t) => t.text())
    expect(texts).toContain('14')
    expect(texts).not.toContain('15')
    expect(texts).toContain('10')
    expect(mountChart(many, 'd2').findAll('text.tick').map((t) => t.text())).not.toContain('1')
  })

  it('上限刻度文字不被上緣切掉', () => {
    const w = mountChart([{ key: 'a', label: '1', value: 230000 }])
    const top = w.findAll('.ytick').at(-1)!
    expect(top.text()).toBe('25萬')
    // 基線 y 減去字高（--fs-2xs 約 10.7 單位，中文字身約 1em）仍要大於 0，留 2 單位餘裕
    expect(Number(top.attributes('y'))).toBeGreaterThanOrEqual(13)
  })

  it('Y 軸文字區寬度放得下「12.5萬」', () => {
    const w = mountChart([{ key: 'a', label: '1', value: 230000 }])
    expect(w.findAll('.ytick').map((t) => t.text())).toEqual(['0', '12.5萬', '25萬'])
    // --fs-2xs 約 10.7 單位，「12.5萬」約 33 單位寬，靠右對齊的 x 至少要 34
    expect(Number(w.find('.ytick').attributes('x'))).toBeGreaterThanOrEqual(34)
  })
})
