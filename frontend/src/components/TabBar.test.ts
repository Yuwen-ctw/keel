import { mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { describe, expect, it } from 'vitest'
import TabBar from './TabBar.vue'

async function mountAt(path: string, draftCount = 0) {
  const stub = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ['/chat', '/chat/:id', '/review', '/overview', '/investments', '/investments/:id', '/budgets/:id', '/records', '/reports', '/settings/:rest(.*)*'].map(
      (p) => ({ path: p, component: stub }),
    ),
  })
  router.push(path)
  await router.isReady()
  return mount(TabBar, { props: { draftCount }, global: { plugins: [router] } })
}

describe('TabBar', () => {
  it('顯示六個分頁', async () => {
    const w = await mountAt('/chat')
    const labels = w.findAll('a').map((a) => a.text().replace(/\d+/g, '').trim())
    expect(labels).toEqual(['對話', '待審核', '總覽', '紀錄', '報表', '設定'])
  })

  it('目前分頁帶 aria-current="page"', async () => {
    const w = await mountAt('/overview')
    const current = w.findAll('a[aria-current="page"]')
    expect(current).toHaveLength(1)
    expect(current[0].text()).toContain('總覽')
  })

  it('子路由仍標示所屬分頁', async () => {
    const w = await mountAt('/settings/accounts')
    expect(w.find('a[aria-current="page"]').text()).toContain('設定')
    const c = await mountAt('/chat/abc')
    expect(c.find('a[aria-current="page"]').text()).toContain('對話')
  })

  it('徽章疊在圖示角落、不佔標籤寬度，兩位數時標籤也不換行', async () => {
    const w = await mountAt('/chat', 42)
    const tab = w.findAll('a')[1]
    expect(tab.get('.label').text()).toBe('待審核')
    expect(tab.get('.icon').find('[data-testid="review-badge"]').text()).toBe('42')
  })

  it('待審核顯示草稿數徽章，0 時不顯示', async () => {
    const w = await mountAt('/chat', 3)
    expect(w.find('[data-testid="review-badge"]').text()).toBe('3')
    const z = await mountAt('/chat', 0)
    expect(z.find('[data-testid="review-badge"]').exists()).toBe(false)
  })

  it('投資、預算明細頁標示總覽分頁', async () => {
    for (const p of ['/investments', '/investments/i1', '/budgets/b1']) {
      const w = await mountAt(p)
      const current = w.findAll('a[aria-current="page"]')
      expect(current).toHaveLength(1)
      expect(current[0].text()).toContain('總覽')
    }
  })
})
