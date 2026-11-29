import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import LineChart from './LineChart.vue'

const pts = [
  { date: '2026-01-01', value: '100000' },
  { date: '2026-06-01', value: '1500000' },
  { date: '2026-11-19', value: '192800' },
]

describe('LineChart', () => {
  it('y 軸標最大與最小值、x 軸標起中迄日期', () => {
    const w = mount(LineChart, { props: { points: pts } })
    expect(w.get('[data-testid="y-max"]').text()).toBe('1,500,000')
    expect(w.get('[data-testid="y-min"]').text()).toBe('100,000')
    expect(w.get('[data-testid="x-start"]').text()).toBe('2026/01/01')
    expect(w.get('[data-testid="x-mid"]').text()).toBe('2026/06/01')
    expect(w.get('[data-testid="x-end"]').text()).toBe('2026/11/19')
    const label = w.get('svg').attributes('aria-label')!
    expect(label).toContain('100,000')
    expect(label).toContain('192,800')
  })

  it('空資料或只有一點：顯示空狀態、不畫 svg', () => {
    for (const points of [[], [pts[0]]]) {
      const w = mount(LineChart, { props: { points } })
      expect(w.find('svg').exists()).toBe(false)
      expect(w.get('[data-testid="chart-empty"]').text()).toBe('沒有資料')
    }
  })

  it('所有值相同：畫水平線不出現 NaN', () => {
    const w = mount(LineChart, { props: { points: [{ date: 'a', value: '5' }, { date: 'b', value: '5' }] } })
    expect(w.get('polyline').attributes('points')).not.toContain('NaN')
  })

  it('點擊顯示最近的點：日期與金額', async () => {
    const w = mount(LineChart, { props: { points: pts } })
    expect(w.find('[data-testid="chart-tip"]').exists()).toBe(false)
    await w.get('svg').trigger('pointerdown', { clientX: 10000 })
    const tip = w.get('[data-testid="chart-tip"]').text()
    expect(tip).toContain('2026/11/19')
    expect(tip).toContain('192,800')
    await w.get('svg').trigger('pointerdown', { clientX: -10000 })
    expect(w.get('[data-testid="chart-tip"]').text()).toContain('2026/01/01')
  })

  it('兩端都是 Excel 匯入的線段畫成虛線', () => {
    const src = [
      { date: '2026-08-31', value: '100', source: 'import' as const },
      { date: '2026-09-30', value: '200', source: 'import' as const },
      { date: '2026-10-31', value: '300', source: 'live' as const },
      { date: '2026-11-24', value: '400', source: 'live' as const },
    ]
    const w = mount(LineChart, { props: { points: src } })
    const imp = w.findAll('[data-testid="line-import"]')
    expect(imp).toHaveLength(1)
    expect(imp[0].attributes('stroke-dasharray')).toBeTruthy()
    expect(imp[0].attributes('points')!.trim().split(/\s+/)).toHaveLength(2)
    const solid = w.findAll('[data-testid="line-computed"]')
    expect(solid).toHaveLength(1)
    expect(solid[0].attributes('points')!.trim().split(/\s+/)).toHaveLength(3)
  })

  it('沒有 Excel 匯入的點：沒有虛線段', () => {
    const w = mount(LineChart, { props: { points: pts.map((p) => ({ ...p, source: 'live' as const })) } })
    expect(w.find('[data-testid="line-import"]').exists()).toBe(false)
    expect(w.get('[data-testid="line-computed"]').attributes('points')!.trim().split(/\s+/)).toHaveLength(3)
  })

  it('點擊顯示日期、金額與來源', async () => {
    const src = [
      { date: '2026-09-30', value: '100', source: 'import' as const },
      { date: '2026-10-31', value: '200', source: 'computed' as const },
      { date: '2026-11-24', value: '300', source: 'live' as const },
    ]
    const w = mount(LineChart, { props: { points: src } })
    await w.get('svg').trigger('pointerdown', { clientX: -10000 })
    expect(w.get('[data-testid="chart-tip"]').text()).toContain('Excel 匯入')
    await w.get('svg').trigger('pointerdown', { clientX: 10000 })
    expect(w.get('[data-testid="chart-tip"]').text()).toContain('即時計算')
  })

  it('只有兩點：沒有中間日期標籤', () => {
    const w = mount(LineChart, { props: { points: pts.slice(0, 2) } })
    expect(w.find('[data-testid="x-mid"]').exists()).toBe(false)
    expect(w.find('[data-testid="x-start"]').exists()).toBe(true)
    expect(w.find('[data-testid="x-end"]').exists()).toBe(true)
  })

  it('滑鼠移出或點圖表以外的地方會收起提示；資料變少時不報錯', async () => {
    const w = mount(LineChart, { props: { points: pts }, attachTo: document.body })
    await w.get('svg').trigger('pointerdown', { clientX: 10000 })
    expect(w.find('[data-testid="chart-tip"]').exists()).toBe(true)
    await w.get('svg').trigger('pointerleave', { pointerType: 'mouse' })
    expect(w.find('[data-testid="chart-tip"]').exists()).toBe(false)
    await w.get('svg').trigger('pointerdown', { clientX: 10000 })
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await w.vm.$nextTick()
    expect(w.find('[data-testid="chart-tip"]').exists()).toBe(false)
    await w.get('svg').trigger('pointerdown', { clientX: 10000 })
    await w.setProps({ points: [] })
    expect(w.find('[data-testid="chart-tip"]').exists()).toBe(false)
    w.unmount()
  })

  it('x 軸依時間比例排列，日期不均勻時點位間距成比例', () => {
    const uneven = [
      { date: '2026-01-01', value: '100' },
      { date: '2026-01-02', value: '200' },
      { date: '2026-01-31', value: '300' },
    ]
    const w = mount(LineChart, { props: { points: uneven } })
    const xs = w.get('polyline').attributes('points')!.trim().split(/\s+/).map((p) => Number(p.split(',')[0]))
    expect((xs[1] - xs[0]) / (xs[2] - xs[0])).toBeCloseTo(1 / 30, 1)
  })

  it('中間日期標籤取最接近時間中點的點', () => {
    const four = [
      { date: '2026-01-01', value: '100' },
      { date: '2026-01-02', value: '200' },
      { date: '2026-01-17', value: '300' },
      { date: '2026-01-31', value: '400' },
    ]
    const w = mount(LineChart, { props: { points: four } })
    expect(w.get('[data-testid="x-mid"]').text()).toBe('2026/01/17')
  })

  it('y 軸左邊距隨字級放大，刻度不被裁切', () => {
    const big = [{ date: '2026-01-01', value: '-12345678' }, { date: '2026-06-01', value: '12345678' }]
    const at = (px: string) => {
      document.documentElement.style.fontSize = px
      const x = Number(mount(LineChart, { props: { points: big } }).get('[data-testid="y-min"]').attributes('x'))
      document.documentElement.style.fontSize = ''
      return x
    }
    const x15 = at('15px')
    const x18 = at('18px')
    // 刻度字級為根字級的 0.7333，數字每字約 0.6 個字級寬
    expect(x18).toBeGreaterThanOrEqual(11 * 18 * 0.7333 * 0.6)
    expect(x18).toBeGreaterThan(x15)
  })

  it('中間日期與起迄日期重疊時不顯示中間日期', () => {
    const big = [
      { date: '2025-11-30', value: '6218276' },
      { date: '2026-05-31', value: '9819802' },
      { date: '2026-11-29', value: '8750270' },
    ]
    document.documentElement.style.fontSize = '18px'
    const w = mount(LineChart, { props: { points: big } })
    document.documentElement.style.fontSize = ''
    expect(w.find('[data-testid="x-mid"]').exists()).toBe(false)
    expect(w.find('[data-testid="x-start"]').exists()).toBe(true)
    expect(w.find('[data-testid="x-end"]').exists()).toBe(true)
  })
})

describe('LineChart 字體大小', () => {
  it('切換字體大小後左邊距依新的根字級重算', async () => {
    const { nextTick } = await import('vue')
    const { setFontSize } = await import('../lib/fontSize')
    let px = '18px'
    const orig = window.getComputedStyle
    const spy = vi
      .spyOn(window, 'getComputedStyle')
      .mockImplementation((el: Element) => (el === document.documentElement ? ({ fontSize: px } as CSSStyleDeclaration) : orig(el)))
    setFontSize('md')
    const w = mount(LineChart, { props: { points: pts } })
    const firstX = () => Number(w.get('polyline').attributes('points')!.split(' ')[0].split(',')[0])
    const before = firstX()
    px = '20px'
    setFontSize('lg')
    await nextTick()
    expect(firstX()).toBeGreaterThan(before)
    spy.mockRestore()
    setFontSize('md')
  })
})
