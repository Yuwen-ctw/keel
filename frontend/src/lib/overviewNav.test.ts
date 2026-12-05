import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Router } from 'vue-router'
import { currentHistoryPosition, goBackOr, overviewQuery, parseOverviewQuery, saveOverviewScroll, takeOverviewScroll } from './overviewNav'

afterEach(() => window.history.replaceState(null, ''))

describe('overviewNav', () => {
  it('parseOverviewQuery：預設與不認得的值', () => {
    expect(parseOverviewQuery({})).toEqual({ tab: 'budget', period: 'month' })
    expect(parseOverviewQuery({ tab: 'nw', period: 'year' })).toEqual({ tab: 'nw', period: 'year' })
    expect(parseOverviewQuery({ tab: 'xxx', period: 'q' })).toEqual({ tab: 'budget', period: 'month' })
  })

  it('overviewQuery：預設值不帶參數', () => {
    expect(overviewQuery('budget', 'month')).toEqual({})
    expect(overviewQuery('inv', 'year')).toEqual({ tab: 'inv', period: 'year' })
  })

  it('goBackOr：上一頁是總覽時 back，否則 push fallback', () => {
    const router = { back: vi.fn(), push: vi.fn() } as unknown as Router
    window.history.replaceState({ back: '/overview?tab=nw' }, '')
    goBackOr(router, '/overview?tab=nw')
    expect(router.back).toHaveBeenCalledTimes(1)
    expect(router.push).not.toHaveBeenCalled()

    window.history.replaceState({ back: '/records' }, '')
    goBackOr(router, '/overview?tab=nw')
    expect(router.back).toHaveBeenCalledTimes(1)
    expect(router.push).toHaveBeenCalledWith('/overview?tab=nw')

    window.history.replaceState(null, '')
    goBackOr(router, '/overview')
    expect(router.push).toHaveBeenLastCalledWith('/overview')
  })

  it('currentHistoryPosition：取 history.state.position，沒有時為 undefined', () => {
    window.history.replaceState({ position: 3 }, '')
    expect(currentHistoryPosition()).toBe(3)
    window.history.replaceState(null, '')
    expect(currentHistoryPosition()).toBeUndefined()
  })

  it('捲動位置以總覽的 history position 為鍵，取出一次後清除', () => {
    saveOverviewScroll(3, 420)
    window.history.replaceState({ position: 4 }, '')
    expect(takeOverviewScroll()).toBeUndefined()
    window.history.replaceState({ position: 3 }, '')
    expect(takeOverviewScroll()).toBe(420)
    expect(takeOverviewScroll()).toBeUndefined()
  })

  it('位置未知時不存', () => {
    saveOverviewScroll(undefined, 420)
    window.history.replaceState({ position: 3 }, '')
    expect(takeOverviewScroll()).toBeUndefined()
  })

  it('存入某位置時清掉之後位置的舊項目（歷史被截斷），保留之前的位置', () => {
    saveOverviewScroll(4, 80)
    saveOverviewScroll(5, 100)
    saveOverviewScroll(6, 200)
    saveOverviewScroll(5, 50)
    window.history.replaceState({ position: 6 }, '')
    expect(takeOverviewScroll()).toBeUndefined()
    window.history.replaceState({ position: 5 }, '')
    expect(takeOverviewScroll()).toBe(50)
    window.history.replaceState({ position: 4 }, '')
    expect(takeOverviewScroll()).toBe(80)
  })
})
