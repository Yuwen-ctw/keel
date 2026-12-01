import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../../lib/api', async (orig) => ({
  ...(await orig<typeof import('../../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import DietRecords from './DietRecords.vue'
import { ApiError } from '../../lib/api'
import { clearNotice, notice } from '../../lib/notice'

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

enableAutoUnmount(afterEach)

beforeEach(() => {
  clearNotice()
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
    expect(heads[0]).toContain('2 筆')
    expect(heads[1]).toContain('11/25（三）')
    expect(heads[1]).toContain('1 筆')
    const total = w.find('[data-testid="day-total"]')
    expect(total.find('[data-col="energy"]').text()).toBe('1,420')
    expect(total.find('[data-col="protein"]').text()).toBe('68')
    expect(w.findAll('[data-testid="meal-row"]')).toHaveLength(0)
    expect(w.findAll('[data-testid="meal-group"]')).toHaveLength(2)
    expect(mealPaths()[0]).not.toContain('include_drafts')
    expect(w.findAll('[role="region"]').map((r) => r.attributes('aria-label'))).toEqual(['飲食紀錄 11/26（四）', '飲食紀錄 11/25（三）'])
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

  it('各期間送出對應的 from/to', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-11-22T04:00:00Z'))
    try {
      const w = mount(DietRecords)
      await flushPromises()
      const q = () => new URLSearchParams(mealPaths().at(-1)!.split('?')[1])
      expect([q().get('from'), q().get('to')]).toEqual(['2026-11-01', '2026-11-22'])
      const expected: [string, string, string][] = [
        ['上月', '2026-10-01', '2026-10-31'],
        ['近三個月', '2026-09-01', '2026-11-22'],
        ['今年', '2026-01-01', '2026-11-22'],
      ]
      for (const [label, from, to] of expected) {
        await w.findAll('.chip').find((b) => b.text() === label)!.trigger('click')
        await flushPromises()
        expect([q().get('from'), q().get('to')]).toEqual([from, to])
      }
      expect(w.findAll('.chip').map((b) => b.text())).toEqual(['本月', '上月', '近三個月', '今年', '自訂'])
    } finally {
      vi.useRealTimers()
    }
  })

  it('自訂期間超過 400 天顯示錯誤且不查詢', async () => {
    const w = mount(DietRecords)
    await flushPromises()
    await w.findAll('.chip').find((b) => b.text() === '自訂')!.trigger('click')
    await flushPromises()
    const before = mealPaths().length
    await w.find('input[aria-label="起始日期"]').setValue('2025-01-01')
    await w.find('input[aria-label="結束日期"]').setValue('2026-02-05')
    await flushPromises()
    expect(w.find('[role="alert"]').text()).toContain('400')
    expect(mealPaths()).toHaveLength(before)
    await w.find('input[aria-label="結束日期"]').setValue('2026-02-04')
    await flushPromises()
    expect(w.find('[role="alert"]').exists()).toBe(false)
    expect(mealPaths()).toHaveLength(before + 1)
  })

  it('快速連續輸入只送出一次查詢', async () => {
    vi.useFakeTimers()
    try {
      const w = mount(DietRecords)
      await flushPromises()
      const before = mealPaths().length
      const input = w.find('input[type="search"]')
      for (const v of ['牛', '牛肉', '牛肉麵']) {
        await input.setValue(v)
        await vi.advanceTimersByTimeAsync(100)
      }
      await vi.advanceTimersByTimeAsync(400)
      await flushPromises()
      expect(mealPaths()).toHaveLength(before + 1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('日合計避免浮點誤差', async () => {
    apiMock.mockImplementation(async () => ({
      entries: [
        meal({ id: 'x', eaten_at: '2026-11-26T04:00:00Z' }, '0.1', '0.1'),
        meal({ id: 'y', eaten_at: '2026-11-26T05:00:00Z' }, '0.2', '0.2'),
      ],
    }))
    const w = mount(DietRecords)
    await flushPromises()
    const total = w.find('[data-testid="day-total"]')
    expect(total.find('[data-col="energy"]').text()).toBe('0.3')
    expect(total.find('[data-col="protein"]').text()).toBe('0.3')
  })

  it('點列開啟修改表單', async () => {
    const w = mount(DietRecords, { attachTo: document.body })
    await flushPromises()
    await w.find('[data-testid="meal-group"]').trigger('click')
    await w.find('[data-testid="meal-row"]').trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('修改飲食紀錄')
  })

  it('重新查詢後保留同一天同一餐別的展開狀態', async () => {
    vi.useFakeTimers()
    try {
      const w = mount(DietRecords)
      await flushPromises()
      await w.find('[data-testid="meal-group"]').trigger('click')
      expect(w.findAll('[data-testid="meal-row"]')).toHaveLength(2)
      // 第二次回傳不同的紀錄（同一天、同一餐別），以證明列來自重新載入的資料
      apiMock.mockImplementation(async () => ({
        entries: [meal({ id: 'n', eaten_at: '2026-11-26T05:00:00Z', name: '新的滷肉飯' }, '700', '25')],
      }))
      const before = mealPaths().length
      await w.find('input[type="search"]').setValue('滷')
      await vi.advanceTimersByTimeAsync(400)
      await flushPromises()
      expect(mealPaths()).toHaveLength(before + 1)
      const rows = w.findAll('[data-testid="meal-row"]')
      expect(rows).toHaveLength(1)
      expect(rows[0].text()).toContain('新的滷肉飯')
    } finally {
      vi.useRealTimers()
    }
  })

  it('重新查詢後該餐別已無紀錄：不報錯，其他照常顯示', async () => {
    vi.useFakeTimers()
    try {
      const w = mount(DietRecords)
      await flushPromises()
      await w.find('[data-testid="meal-group"]').trigger('click')
      apiMock.mockImplementation(async () => ({ entries: [meals[2]] }))
      await w.find('input[type="search"]').setValue('沙')
      await vi.advanceTimersByTimeAsync(400)
      await flushPromises()
      const heads = w.findAll('[data-testid="day-head"]')
      expect(heads).toHaveLength(1)
      expect(heads[0].text()).toContain('11/25（三）')
      expect(w.findAll('[data-testid="meal-group"]')).toHaveLength(1)
      expect(w.findAll('[data-testid="meal-row"]')).toHaveLength(0)
    } finally {
      vi.useRealTimers()
    }
  })

  describe('預排列', () => {
    const upcomingMeals = () => [
      meal({ id: 'u1', event_id: 'eu1', eaten_at: '2026-12-03T04:00:00Z', eaten_on: '2026-12-03', name: '預排便當' }, '600', '30'),
      meal({ id: 'u2', event_id: 'eu2', event_status: 'draft', eaten_at: '2026-12-03T10:00:00Z', eaten_on: '2026-12-03', name: '草稿晚餐' }, '700', '35'),
    ]
    const stubs = {
      DraftCard: { name: 'DraftCard', props: ['eventId'], emits: ['changed'], template: '<div data-testid="dc" />' },
      MealForm: { name: 'MealForm', props: ['entry', 'mode'], emits: ['saved', 'cancel'], template: '<div data-testid="mf" />' },
    }
    const q = () => new URLSearchParams(mealPaths().at(-1)!.split('?')[1])
    const setup = (entries: unknown[], upcoming: unknown[]) =>
      apiMock.mockImplementation(async (_m: string, p: string) => {
        if (p.startsWith('/v1/diet/meals')) return { entries, upcoming }
        throw new Error('unexpected ' + p)
      })
    const mountAt = async () => {
      vi.useFakeTimers({ toFake: ['Date'] })
      vi.setSystemTime(new Date('2026-12-01T04:00:00Z'))
      const w = mount(DietRecords, { global: { stubs }, attachTo: document.body })
      await flushPromises()
      return w
    }
    afterEach(() => vi.useRealTimers())

    it('本月請求帶 upcoming=true、to 為今天；上月沒有 upcoming', async () => {
      setup(meals, [])
      const w = await mountAt()
      expect(q().get('upcoming')).toBe('true')
      expect(q().get('to')).toBe('2026-12-01')
      await w.findAll('.chip').find((b) => b.text() === '上月')!.trigger('click')
      await flushPromises()
      expect(q().has('upcoming')).toBe(false)
      expect(q().get('to')).toBe('2026-11-30')
    })

    it('預排列排在最前，帶標記，日合計不含草稿；今天的列無標記', async () => {
      setup([meal({ id: 't', eaten_at: '2026-12-01T04:00:00Z', eaten_on: '2026-12-01', name: '今日早餐' }, '300', '10')], upcomingMeals())
      const w = await mountAt()
      const heads = w.findAll('[data-testid="day-head"]').map((h) => h.text())
      expect(heads[0]).toContain('12/03（四）')
      expect(heads[0]).toContain('2 筆')
      expect(heads[1]).toContain('12/01（二）')
      for (const g of w.findAll('[data-testid="meal-group"]')) await g.trigger('click')
      const rows = w.findAll('[data-testid="meal-row"]')
      expect(rows).toHaveLength(3)
      expect(rows.map((r) => r.find('[data-testid="badge-upcoming"]').exists())).toEqual([true, true, false])
      expect(rows.map((r) => r.find('[data-testid="badge-draft"]').exists())).toEqual([false, true, false])
      const totals = w.findAll('[data-testid="day-total"]')
      expect(totals[0].find('[data-col="energy"]').text()).toBe('600')
      expect(totals[1].find('[data-col="energy"]').text()).toBe('300')
    })

    it('點草稿開啟 DraftCard，點已確認開啟 MealForm', async () => {
      setup([], upcomingMeals())
      const w = await mountAt()
      await w.find('[data-testid="meal-group"]').trigger('click')
      await w.findAll('[data-testid="meal-row"]')[1].trigger('click')
      await flushPromises()
      expect(w.findComponent({ name: 'DraftCard' }).props('eventId')).toBe('eu2')
      expect(w.findComponent({ name: 'MealForm' }).exists()).toBe(false)
      w.findComponent({ name: 'DraftCard' }).vm.$emit('changed', { id: 'eu2', status: 'confirmed' })
      await flushPromises()
      expect(w.findComponent({ name: 'DraftCard' }).exists()).toBe(false)
      await w.findAll('[data-testid="meal-row"]')[0].trigger('click')
      await flushPromises()
      expect(w.findComponent({ name: 'MealForm' }).props('entry').id).toBe('u1')
    })

    it('草稿卡修改後仍是草稿：只重新載入，草稿卡不關閉', async () => {
      setup([], upcomingMeals())
      const w = await mountAt()
      await w.find('[data-testid="meal-group"]').trigger('click')
      await w.findAll('[data-testid="meal-row"]')[1].trigger('click')
      await flushPromises()
      const before = mealPaths().length
      w.findComponent({ name: 'DraftCard' }).vm.$emit('changed', { id: 'eu2', status: 'draft' })
      await flushPromises()
      expect(mealPaths().length).toBe(before + 1)
      expect(w.findComponent({ name: 'DraftCard' }).exists()).toBe(true)
    })

    it('只有預排列時不顯示無紀錄', async () => {
      setup([], upcomingMeals())
      const w = await mountAt()
      expect(w.text()).not.toContain('無紀錄')
      expect(w.findAll('[data-testid="day-head"]')).toHaveLength(1)
    })

    it('沒有任何紀錄時顯示無紀錄', async () => {
      setup([], [])
      const w = await mountAt()
      expect(w.text()).toContain('無紀錄')
    })

    it('自訂期間：整段在未來只查預排；跨過今天截到今天並帶 upcoming_to', async () => {
      setup([], upcomingMeals())
      const w = await mountAt()
      await w.findAll('.chip').find((b) => b.text() === '自訂')!.trigger('click')
      await w.find('input[aria-label="起始日期"]').setValue('2026-12-05')
      await w.find('input[aria-label="結束日期"]').setValue('2026-12-10')
      await flushPromises()
      expect(q().get('upcoming')).toBe('only')
      expect(q().get('upcoming_from')).toBe('2026-12-05')
      expect(q().get('upcoming_to')).toBe('2026-12-10')
      expect(q().has('from')).toBe(false)
      await w.find('input[aria-label="起始日期"]').setValue('2026-11-20')
      await flushPromises()
      expect(q().get('from')).toBe('2026-11-20')
      expect(q().get('to')).toBe('2026-12-01')
      expect(q().get('upcoming')).toBe('true')
      expect(q().get('upcoming_to')).toBe('2026-12-10')
    })

    it('自訂期間只填起日或只填迄日都不查詢', async () => {
      setup([], [])
      const w = await mountAt()
      await w.findAll('.chip').find((b) => b.text() === '自訂')!.trigger('click')
      const before = mealPaths().length
      await w.find('input[aria-label="起始日期"]').setValue('2026-11-20')
      await flushPromises()
      expect(mealPaths()).toHaveLength(before)
      await w.find('input[aria-label="起始日期"]').setValue('')
      await w.find('input[aria-label="結束日期"]').setValue('2026-12-10')
      await flushPromises()
      expect(mealPaths()).toHaveLength(before)
    })
  })

  describe('手動新增', () => {
    const dlg = () => document.body.querySelector('[role="dialog"]') as HTMLElement | null
    const nameInput = () => dlg()!.querySelector('input[name="name"]') as HTMLInputElement
    const fill = async (name: string) => {
      nameInput().value = name
      nameInput().dispatchEvent(new Event('input'))
      await flushPromises()
    }
    const save = async () => {
      dlg()!.querySelector('form')!.dispatchEvent(new Event('submit'))
      await flushPromises()
    }
    const openAdd = async (w: ReturnType<typeof mount>) => {
      await w.find('button[aria-label="新增飲食紀錄"]').trigger('click')
      await flushPromises()
    }
    const manualIds = () => apiMock.mock.calls.filter((c) => c[1] === '/v1/events/manual').map((c) => c[2].id)

    it('按＋開啟新增表單，儲存後關閉並重新載入列表', async () => {
      apiMock.mockImplementation(async (m: string, p: string) => {
        if (p.startsWith('/v1/diet/meals')) return { entries: meals }
        if (m === 'POST' && p === '/v1/events/manual') return { created: true, event: {} }
        throw new Error('unexpected ' + p)
      })
      const w = mount(DietRecords, { attachTo: document.body })
      await flushPromises()
      expect(mealPaths()).toHaveLength(1)
      await openAdd(w)
      expect(dlg()!.getAttribute('aria-label')).toBe('新增飲食紀錄')
      await fill('白飯')
      await save()
      expect(dlg()).toBeNull()
      expect(mealPaths()).toHaveLength(2)
      expect(notice.value).toBe('已新增')
    })

    it('回應遺失後關閉再開啟恢復上次內容', async () => {
      let fail = true
      apiMock.mockImplementation(async (m: string, p: string) => {
        if (p.startsWith('/v1/diet/meals')) return { entries: meals }
        if (m === 'POST' && p === '/v1/events/manual') {
          if (fail) throw new ApiError(500, 'internal', '伺服器錯誤')
          return { created: true, event: {} }
        }
        throw new Error('unexpected ' + p)
      })
      const w = mount(DietRecords, { attachTo: document.body })
      await flushPromises()
      await openAdd(w)
      await fill('白飯')
      await save()
      expect(dlg()).not.toBeNull()
      ;(dlg()!.querySelector('button[aria-label="關閉"]') as HTMLElement).click()
      await flushPromises()
      expect(dlg()).toBeNull()
      await openAdd(w)
      expect(nameInput().value).toBe('白飯')
      fail = false
      await save()
      const ids = manualIds()
      expect(ids).toHaveLength(2)
      expect(ids[1]).toBe(ids[0])
      expect(dlg()).toBeNull()
    })

    it('儲存中關閉面板：請求完成後仍重新載入並提示已新增', async () => {
      let resolve!: (v: unknown) => void
      apiMock.mockImplementation(async (m: string, p: string) => {
        if (p.startsWith('/v1/diet/meals')) return { entries: meals }
        if (m === 'POST' && p === '/v1/events/manual') return new Promise((r) => (resolve = r))
        throw new Error('unexpected ' + p)
      })
      const w = mount(DietRecords, { attachTo: document.body })
      await flushPromises()
      await openAdd(w)
      await fill('白飯')
      await save()
      ;(dlg()!.querySelector('button[aria-label="關閉"]') as HTMLElement).click()
      await flushPromises()
      expect(dlg()).toBeNull()
      expect(mealPaths()).toHaveLength(1)
      resolve({ created: true, event: {} })
      await flushPromises()
      expect(mealPaths()).toHaveLength(2)
      expect(notice.value).toBe('已新增')
    })

    it('不確定錯誤後重試儲存中關閉再開啟：表單空白，成功後列表重載且表單仍空白', async () => {
      let resolve!: (v: unknown) => void
      let posts = 0
      apiMock.mockImplementation(async (m: string, p: string) => {
        if (p.startsWith('/v1/diet/meals')) return { entries: meals }
        if (m === 'POST' && p === '/v1/events/manual') {
          if (posts++ === 0) throw new ApiError(500, 'internal', '伺服器錯誤')
          return new Promise((r) => (resolve = r))
        }
        throw new Error('unexpected ' + p)
      })
      const w = mount(DietRecords, { attachTo: document.body })
      await flushPromises()
      await openAdd(w)
      await fill('白飯')
      await save()
      expect(dlg()).not.toBeNull()
      await save()
      ;(dlg()!.querySelector('button[aria-label="關閉"]') as HTMLElement).click()
      await flushPromises()
      await openAdd(w)
      expect(nameInput().value).toBe('')
      const before = mealPaths().length
      resolve({ created: true, event: {} })
      await flushPromises()
      expect(mealPaths()).toHaveLength(before + 1)
      expect(notice.value).toBe('已新增')
      expect(nameInput().value).toBe('')
    })

    it('新增的紀錄落在目前列表期間之外仍提示已新增', async () => {
      apiMock.mockImplementation(async (m: string, p: string) => {
        if (p.startsWith('/v1/diet/meals')) return { entries: meals }
        if (m === 'POST' && p === '/v1/events/manual') return { created: true, event: {} }
        throw new Error('unexpected ' + p)
      })
      vi.useFakeTimers({ toFake: ['Date'] })
      vi.setSystemTime(new Date('2026-11-22T04:00:00Z'))
      try {
        const w = mount(DietRecords, { attachTo: document.body })
        await flushPromises()
        await w.findAll('.chip').find((b) => b.text() === '上月')!.trigger('click')
        await flushPromises()
        const before = mealPaths().length
        await openAdd(w)
        await fill('白飯')
        await save()
        expect(dlg()).toBeNull()
        expect(notice.value).toBe('已新增')
        expect(mealPaths()).toHaveLength(before + 1)
        const q = new URLSearchParams(mealPaths().at(-1)!.split('?')[1])
        expect([q.get('from'), q.get('to')]).toEqual(['2026-10-01', '2026-10-31'])
        expect(w.text()).not.toContain('白飯')
      } finally {
        vi.useRealTimers()
      }
    })
  })
})
