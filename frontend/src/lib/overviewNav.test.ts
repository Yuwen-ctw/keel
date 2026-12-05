import { afterEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import {
  currentHistoryPosition,
  goBackOr,
  overviewQuery,
  parseOverviewQuery,
  saveOverviewScroll,
  takeOverviewScroll,
  trackHistoryNavigation,
} from './overviewNav'

const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:p(.*)*', component: { render: () => null } }] })
trackHistoryNavigation(router)
// 以瀏覽紀錄移動（router.back()）完成一次換頁
async function navigateByHistory() {
  await router.push('/a')
  await router.push('/b')
  router.back()
  await router.isReady()
  await new Promise((r) => setTimeout(r))
}
// 以新 push 完成一次換頁
const navigateByPush = () => router.push('/c' + Math.random())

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

  it('經由瀏覽紀錄移動進入時取出並清除；以總覽的 history position 為鍵', async () => {
    saveOverviewScroll(3, 420)
    await navigateByHistory()
    window.history.replaceState({ position: 4 }, '')
    expect(takeOverviewScroll()).toBeUndefined()
    saveOverviewScroll(3, 420)
    await navigateByHistory()
    window.history.replaceState({ position: 3 }, '')
    expect(takeOverviewScroll()).toBe(420)
    await navigateByHistory()
    expect(takeOverviewScroll()).toBeUndefined()
  })

  it('同一次換頁只取一次：未再換頁時第二次取不到', async () => {
    saveOverviewScroll(3, 420)
    await navigateByHistory()
    window.history.replaceState({ position: 4 }, '')
    expect(takeOverviewScroll()).toBeUndefined()
    window.history.replaceState({ position: 3 }, '')
    expect(takeOverviewScroll()).toBeUndefined()
  })

  it('新 push 進入時不恢復，並清掉這個位置以後的舊項目、保留之前的', async () => {
    saveOverviewScroll(2, 90)
    saveOverviewScroll(3, 420)
    saveOverviewScroll(4, 70)
    await navigateByPush()
    window.history.replaceState({ position: 3 }, '')
    expect(takeOverviewScroll()).toBeUndefined()
    for (const [pos, top] of [[3, undefined], [4, undefined], [2, 90]] as const) {
      await navigateByHistory()
      window.history.replaceState({ position: pos }, '')
      expect(takeOverviewScroll()).toBe(top)
    }
  })

  it('位置未知時不存', async () => {
    saveOverviewScroll(undefined, 420)
    await navigateByHistory()
    window.history.replaceState({ position: 3 }, '')
    expect(takeOverviewScroll()).toBeUndefined()
  })

  it('存入某位置時清掉之後位置的舊項目（歷史被截斷），保留之前的位置', async () => {
    saveOverviewScroll(4, 80)
    saveOverviewScroll(5, 100)
    saveOverviewScroll(6, 200)
    saveOverviewScroll(5, 50)
    for (const [pos, top] of [[6, undefined], [5, 50], [4, 80]] as const) {
      await navigateByHistory()
      window.history.replaceState({ position: pos }, '')
      expect(takeOverviewScroll()).toBe(top)
    }
  })
})
