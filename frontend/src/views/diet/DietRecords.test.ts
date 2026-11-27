import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import DietRecords from './DietRecords.vue'
import { ApiError } from '../../lib/api'

const zero = { energy: '0', protein: '0', fat: '0', saturated_fat: '0', trans_fat: '0', carbohydrate: '0', sugar: '0', sodium: '0', fiber: '0' }
const meal = (o: Record<string, unknown>, energy = '500', protein = '20') => ({
  id: 'm1', event_id: 'e1', event_status: 'confirmed', eaten_at: '2026-11-26T04:00:00Z', eaten_on: '2026-11-26',
  meal_tag: 'lunch', name: '雞胸便當', food_id: null, quantity: null, unit: null,
  nutrients: { ...zero, energy, protein }, source: 'user', note: null, ...o,
})
const meals = [
  meal({ id: 'a', eaten_at: '2026-11-26T04:00:00Z' }, '900', '40'),
  meal({ id: 'b', eaten_at: '2026-11-26T10:00:00Z', name: '牛肉麵' }, '520', '28'),
  meal({ id: 'c', eaten_at: '2026-11-25T04:00:00Z', eaten_on: '2026-11-25', name: '沙拉' }, '300', '10'),
]
const mealPaths = () => apiMock.mock.calls.map((c) => c[1] as string).filter((p) => p.startsWith('/v1/diet/meals'))

beforeEach(() => {
  apiMock.mockReset()
  apiMock.mockImplementation(async (_m: string, p: string) => {
    if (p.startsWith('/v1/diet/meals')) return { entries: meals }
    throw new Error('unexpected ' + p)
  })
})

describe('DietRecords', () => {
  it('依日分組並顯示日合計', async () => {
    const w = mount(DietRecords)
    await flushPromises()
    const heads = w.findAll('[data-testid="day-head"]').map((h) => h.text())
    expect(heads).toHaveLength(2)
    expect(heads[0]).toContain('11/26（四）')
    expect(heads[0]).toContain('熱量 1,420')
    expect(heads[0]).toContain('蛋白質 68 g')
    expect(heads[1]).toContain('11/25（三）')
    expect(w.findAll('[data-testid="meal-row"]')).toHaveLength(3)
    expect(mealPaths()[0]).not.toContain('include_drafts')
  })

  it('輸入關鍵字後以 q 重新查詢', async () => {
    vi.useFakeTimers()
    try {
      const w = mount(DietRecords)
      await flushPromises()
      await w.find('input[type="search"]').setValue('牛肉')
      await vi.advanceTimersByTimeAsync(400)
      await flushPromises()
      expect(mealPaths().at(-1)).toContain('q=%E7%89%9B%E8%82%89')
    } finally {
      vi.useRealTimers()
    }
  })

  it('載入失敗顯示重試', async () => {
    apiMock.mockRejectedValueOnce(new ApiError(500, 'internal', 'x'))
    const w = mount(DietRecords)
    await flushPromises()
    expect(w.text()).toContain('重試')
    await w.find('button.link').trigger('click')
    await flushPromises()
    expect(w.findAll('[data-testid="day-head"]')).toHaveLength(2)
  })

  it('點列開啟修改表單', async () => {
    const w = mount(DietRecords, { attachTo: document.body })
    await flushPromises()
    await w.find('[data-testid="meal-row"]').trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('修改飲食紀錄')
    w.unmount()
  })
})
