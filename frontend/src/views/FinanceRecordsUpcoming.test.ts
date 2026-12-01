import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
vi.mock('../lib/dates', async (orig) => ({
  ...(await orig<typeof import('../lib/dates')>()),
  todayTaipei: () => '2026-12-01',
}))

import FinanceRecords from './FinanceRecords.vue'
import source from './FinanceRecords.vue?raw'
import { resetCatalog } from '../lib/catalog'
import { formatMoney } from '../lib/money'

const cats = [{ id: 'tran', kind: 'expense', name: '交通', parent_id: null, status: 'active', merged_into: null }]
const row = (id: string, date: string, amount: string, over: Record<string, unknown> = {}) => ({
  line_id: id, event_id: `e${id}`, date, amount, currency: 'TWD', category_id: 'tran', category_name: '交通', parent_name: '',
  item: `品項${id}`, merchant: '', note: '', source_type: 'chat', tag_ids: [], budget_override_id: null, status: 'confirmed', ...over,
})

interface Page {
  items: unknown[]
  next?: string
  totals?: { count: number; by_currency: { currency: string; amount: string }[] }
  upcoming?: unknown[]
}
let respond: (params: URLSearchParams) => Page

const listCalls = () =>
  apiMock.mock.calls.filter((c) => String(c[1]).startsWith('/v1/expenses')).map((c) => new URLSearchParams(String(c[1]).split('?')[1]))

beforeEach(() => {
  resetCatalog()
  apiMock.mockReset()
  respond = () => ({ items: [] })
  apiMock.mockImplementation(async (_m: string, path: string) => {
    if (path.startsWith('/v1/categories?kind=expense')) return { items: cats }
    if (path.startsWith('/v1/categories')) return { items: [] }
    if (path.startsWith('/v1/expenses')) {
      const p = respond(new URLSearchParams(path.split('?')[1]))
      return { next: '', totals: { count: p.items.length, by_currency: [] }, ...p }
    }
    return { items: [] }
  })
})

const DraftCardStub = { name: 'DraftCard', props: ['eventId'], emits: ['changed'], template: '<div data-testid="draft-card" />' }
const PostedStub = { name: 'PostedFinanceLine', props: ['line'], template: '<div data-testid="posted-line" />' }

async function mountView(url = '/records') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/records', component: FinanceRecords }] })
  await router.push(url)
  await router.isReady()
  const w = mount(FinanceRecords, {
    global: { plugins: [router], stubs: { DraftCard: DraftCardStub, PostedFinanceLine: PostedStub } },
    attachTo: document.body,
  })
  await flushPromises()
  await expandAll(w)
  return w
}
// 消費類型預設收合，展開後才看得到明細列
async function expandAll(w: VueWrapper) {
  for (const b of w.findAll('[data-testid="type-group"] button[aria-expanded="false"]')) await b.trigger('click')
}

describe('財務紀錄的預排列', () => {
  it('本月：帶預排參數，預排列在最上面並有標記，草稿不計入當日合計，總計只依 totals', async () => {
    respond = () => ({
      items: [row('t', '2026-12-01', '100')],
      upcoming: [row('u1', '2026-12-05', '200'), row('u2', '2026-12-05', '300', { status: 'draft' })],
      totals: { count: 1, by_currency: [{ currency: 'TWD', amount: '100' }] },
    })
    const w = await mountView()
    const q = listCalls()[0]
    expect(q.get('upcoming')).toBe('true')
    expect(q.get('from')).toBe('2026-12-01')
    expect(q.get('to')).toBe('2026-12-01')

    const days = w.findAll('.day')
    expect(days).toHaveLength(2)
    expect(days[0].get('table').attributes('aria-label')).toBe('消費紀錄 12/05')
    const up = days[0].findAll('[data-testid="record"]')
    expect(up).toHaveLength(2)
    expect(up.every((r) => r.find('[data-testid="badge-upcoming"]').exists())).toBe(true)
    expect(up[0].find('[data-testid="badge-draft"]').exists()).toBe(false)
    expect(up[0].attributes('data-draft')).toBeUndefined()
    expect(up[1].get('[data-testid="badge-draft"]').text()).toBe('待確認')
    expect(up[1].attributes('data-draft')).toBeDefined()
    expect(up[0].get('[data-testid="badge-upcoming"]').text()).toBe('預排')
    expect(days[0].get('[data-testid="type-group"]').text()).toBe('交通2200')
    expect(days[0].get('[data-testid="day-total"]').text()).toBe('當日合計200')

    const todayRow = days[1].get('[data-testid="record"]')
    expect(todayRow.find('[data-testid="badge-upcoming"]').exists()).toBe(false)
    expect(todayRow.find('[data-testid="badge-draft"]').exists()).toBe(false)

    expect(w.get('[data-testid="summary"]').text()).toBe('共 1 筆 · 合計 100')
    w.unmount()
  })

  it('全部：範圍到今天為止並帶預排', async () => {
    const w = await mountView('/records?p=all')
    const q = listCalls()[0]
    expect(q.has('from')).toBe(false)
    expect(q.get('to')).toBe('2026-12-01')
    expect(q.get('upcoming')).toBe('true')
    w.unmount()
  })

  it('上月：不帶預排', async () => {
    const w = await mountView('/records?p=last')
    const q = listCalls()[0]
    expect(q.get('from')).toBe('2026-11-01')
    expect(q.get('to')).toBe('2026-11-30')
    expect(q.has('upcoming')).toBe(false)
    w.unmount()
  })

  it('自訂整段在未來：只查預排', async () => {
    const w = await mountView('/records?p=custom&from=2026-12-05&to=2026-12-10')
    const q = listCalls()[0]
    expect(q.has('from')).toBe(false)
    expect(q.has('to')).toBe(false)
    expect(q.get('upcoming')).toBe('only')
    expect(q.get('upcoming_from')).toBe('2026-12-05')
    expect(q.get('upcoming_to')).toBe('2026-12-10')
    w.unmount()
  })

  it('自訂跨過今天：範圍截到今天，預排到結束日', async () => {
    const w = await mountView('/records?p=custom&from=2026-11-20&to=2026-12-10')
    const q = listCalls()[0]
    expect(q.get('from')).toBe('2026-11-20')
    expect(q.get('to')).toBe('2026-12-01')
    expect(q.get('upcoming')).toBe('true')
    expect(q.get('upcoming_to')).toBe('2026-12-10')
    expect(q.has('upcoming_from')).toBe(false)
    w.unmount()
  })

  it('全部都是草稿時，類型小計與當日合計依幣別顯示 0', async () => {
    respond = () => ({
      items: [],
      upcoming: [
        row('u1', '2026-12-05', '10', { currency: 'USD', status: 'draft' }),
        row('u2', '2026-12-05', '300', { status: 'draft' }),
      ],
    })
    const w = await mountView()
    const zero = `${formatMoney('0', { currency: 'TWD' })} + ${formatMoney('0', { currency: 'USD' })}`
    expect(w.get('[data-testid="type-group"]').text()).toBe(`交通2${zero}`)
    expect(w.get('[data-testid="day-total"]').text()).toBe(`當日合計${zero}`)
    w.unmount()
  })

  it('載入更多：第二頁沒有預排，預排列仍在且不重複', async () => {
    respond = (p) =>
      p.has('before')
        ? { items: [row('o', '2026-11-20', '50')] }
        : { items: [row('t', '2026-12-01', '100')], next: 'c1', upcoming: [row('u1', '2026-12-05', '200')] }
    const w = await mountView()
    await w.get('.more button').trigger('click')
    await flushPromises()
    await expandAll(w)
    expect(listCalls()[1].get('before')).toBe('c1')
    expect(w.findAll('.day')).toHaveLength(3)
    expect(w.findAll('[data-testid="badge-upcoming"]')).toHaveLength(1)
    expect(w.findAll('[data-testid="record"]')).toHaveLength(3)
    w.unmount()
  })

  it('只有預排列時不顯示空白狀態，兩者皆空才顯示', async () => {
    respond = () => ({ items: [], upcoming: [row('u1', '2026-12-05', '200')] })
    const w = await mountView()
    expect(w.find('[data-testid="empty-state"]').exists()).toBe(false)
    expect(w.findAll('.day')).toHaveLength(1)
    w.unmount()

    respond = () => ({ items: [], upcoming: [] })
    const w2 = await mountView()
    expect(w2.find('[data-testid="empty-state"]').exists()).toBe(true)
    w2.unmount()
  })

  it('點草稿列打開草稿卡，異動後重新載入；點已確認預排列打開明細', async () => {
    respond = () => ({
      items: [],
      upcoming: [row('u1', '2026-12-05', '200'), row('u2', '2026-12-05', '300', { status: 'draft' })],
    })
    const w = await mountView()
    const recs = w.findAll('[data-testid="record"]')

    await recs[1].trigger('click')
    await flushPromises()
    const card = w.findComponent({ name: 'DraftCard' })
    expect(card.exists()).toBe(true)
    expect(card.props('eventId')).toBe('eu2')
    expect(w.findComponent({ name: 'PostedFinanceLine' }).exists()).toBe(false)

    const before = listCalls().length
    card.vm.$emit('changed', { id: 'eu2', status: 'confirmed' })
    await flushPromises()
    expect(listCalls().length).toBe(before + 1)
    expect(w.findComponent({ name: 'DraftCard' }).exists()).toBe(false)

    await expandAll(w)
    await w.findAll('[data-testid="record"]')[0].trigger('click')
    await flushPromises()
    const posted = w.findComponent({ name: 'PostedFinanceLine' })
    expect(posted.exists()).toBe(true)
    expect((posted.props('line') as { line_id: string }).line_id).toBe('u1')
    expect(w.findComponent({ name: 'DraftCard' }).exists()).toBe(false)
    w.unmount()
  })

  it('草稿卡修改後仍是草稿：只重新載入，草稿卡不關閉', async () => {
    respond = () => ({ items: [], upcoming: [row('u2', '2026-12-05', '300', { status: 'draft' })] })
    const w = await mountView()
    await w.get('[data-testid="record"]').trigger('click')
    await flushPromises()
    const before = listCalls().length
    w.findComponent({ name: 'DraftCard' }).vm.$emit('changed', { id: 'eu2', status: 'draft' })
    await flushPromises()
    expect(listCalls().length).toBe(before + 1)
    expect(w.findComponent({ name: 'DraftCard' }).exists()).toBe(true)
    w.unmount()
  })

  it('草稿只讓名稱與金額變淡，標記不變淡', async () => {
    respond = () => ({ items: [], upcoming: [row('u2', '2026-12-05', '300', { status: 'draft' })] })
    const w = await mountView()
    const rules = [...source.matchAll(/([^{}]+)\{([^}]*opacity[^}]*)\}/g)].map((m) => m[1])
    const parts = rules
      .filter((sel) => sel.includes('data-draft'))
      .flatMap((sel) => sel.split(','))
      .map((p) => p.replace(/\/\*[\s\S]*?\*\//g, '').trim())
    expect(parts.length).toBeGreaterThan(0)
    const faded = parts.flatMap((p) => [...document.querySelectorAll(p)])
    const rec = w.get('[data-testid="record"]').element
    const badge = rec.querySelector('[data-testid="badge-draft"]')!
    expect(badge).not.toBeNull()
    expect(faded.some((el) => el.contains(badge))).toBe(false)
    expect(faded).toContain(rec.querySelector('.name'))
    expect(faded).toContain(rec.querySelector('td.num'))
    w.unmount()
  })

  it('外幣：草稿不計入當日合計', async () => {
    respond = () => ({
      items: [],
      upcoming: [row('u1', '2026-12-05', '10', { currency: 'USD' }), row('u2', '2026-12-05', '300', { status: 'draft' })],
    })
    const w = await mountView()
    expect(w.get('[data-testid="day-total"]').text()).toBe(`當日合計${formatMoney('10.0000', { currency: 'USD' })}`)
    w.unmount()
  })
})
