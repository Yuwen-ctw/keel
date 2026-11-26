import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'

const r = vi.hoisted(() => ({ repair: vi.fn(async () => {}), retry: vi.fn() }))
vi.mock('../lib/chunkRecovery', async (orig) => {
  const actual = await orig<typeof import('../lib/chunkRecovery')>()
  return { ...actual, repairAndReload: () => r.repair(), retry: () => r.retry() }
})

import RecoveryScreen from './RecoveryScreen.vue'
import { recoveryState } from '../lib/chunkRecovery'

afterEach(() => {
  recoveryState.value = null
  r.repair.mockClear()
  r.retry.mockClear()
})

describe('RecoveryScreen', () => {
  it('修復階段顯示更新失敗與修復按鈕', async () => {
    recoveryState.value = { stage: 'repair', url: 'https://app.test/settings', file: '/assets/a.css', at: '2026-11-28T03:00:00.000Z' }
    const w = mount(RecoveryScreen)
    expect(w.text()).toContain('網頁版本更新失敗')
    const btn = w.find('button')
    expect(btn.text()).toBe('修復並重新載入')
    await btn.trigger('click')
    expect(r.repair).toHaveBeenCalled()
  })

  it('錯誤階段顯示網頁無法載入、網址、檔名、時間與再試一次', async () => {
    recoveryState.value = { stage: 'error', url: 'https://app.test/settings', file: '/assets/a.css', at: '2026-11-28T03:00:00.000Z' }
    const w = mount(RecoveryScreen)
    expect(w.text()).toContain('網頁無法載入')
    expect(w.text()).toContain('https://app.test/settings')
    expect(w.text()).toContain('/assets/a.css')
    expect(w.text()).toContain('2026-11-28T03:00:00.000Z')
    expect(w.text()).not.toContain('修復並重新載入')
    const btn = w.find('button')
    expect(btn.text()).toBe('再試一次')
    await btn.trigger('click')
    expect(r.retry).toHaveBeenCalled()
  })

  it('離線階段顯示目前離線與再試一次，不提供修復', async () => {
    recoveryState.value = { stage: 'offline', url: 'https://app.test/settings', file: '', at: '2026-11-28T03:00:00.000Z' }
    const w = mount(RecoveryScreen)
    expect(w.text()).toContain('目前離線')
    expect(w.text()).not.toContain('修復並重新載入')
    const btn = w.find('button')
    expect(btn.text()).toBe('再試一次')
    await btn.trigger('click')
    expect(r.retry).toHaveBeenCalled()
  })
})
