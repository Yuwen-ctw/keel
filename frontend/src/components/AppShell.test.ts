import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: vi.fn().mockResolvedValue({ count: 0, expense_totals: [] }),
}))

import AppShell from './AppShell.vue'
import { notice, showNotice } from '../lib/notice'

describe('AppShell', () => {
  it('頁首不放幣別說明（移到設定）', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/a', component: { template: '<div/>' } }] })
    await router.push('/a')
    const w = mount(AppShell, { global: { plugins: [router] } })
    await flushPromises()
    expect(w.text()).not.toContain('金額單位')
    expect(w.find('[data-testid="currency-note"]').exists()).toBe(false)
  })

  it('換頁時清除全域錯誤提示', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/a', component: { template: '<div/>' } },
        { path: '/b', component: { template: '<div/>' } },
      ],
    })
    await router.push('/a')
    const w = mount(AppShell, { global: { plugins: [router] } })
    await flushPromises()
    showNotice('讀取失敗')
    await flushPromises()
    expect(w.text()).toContain('讀取失敗')
    await router.push('/b')
    await flushPromises()
    expect(notice.value).toBeNull()
    expect(w.text()).not.toContain('讀取失敗')
  })
})
