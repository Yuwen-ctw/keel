import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))
import BatchEditBody from './BatchEditBody.vue'
import { resetCatalog } from '../lib/catalog'
import { ApiError } from '../lib/api'
import { clearNotice, notice } from '../lib/notice'
import type { BatchRow, BatchView, EventDoc } from '../lib/events'

const cat = (id: string, name: string, parent_id: string | null = null, kind = 'expense') => ({
  id, kind, name, parent_id, status: 'active', merged_into: null,
})

function routeCatalogResult(path: string) {
  if (path.startsWith('/v1/categories?kind=expense')) return { items: [cat('c-life', '生活'), cat('c-eat', '吃', 'c-life')] }
  if (path.startsWith('/v1/categories?kind=tag')) return { items: [cat('t-out', '外食', null, 'tag'), cat('t-late', '宵夜', null, 'tag')] }
    return { items: [] }
}

function routeCatalog() {
  apiMock.mockImplementation(async (_m: string, path: string) => routeCatalogResult(path))
}

const row = (id: string, over: Partial<BatchRow> = {}): BatchRow => ({
  line_id: id,
  selected: true,
  occurred_on: '2026-12-03',
  merchant: '',
  item: '',
  note: '',
  amount: '100',
  currency: 'TWD',
  category_id: 'c-life',
  tag_ids: [],
  applicable: true,
  ...over,
})

const rows = (): BatchRow[] => [
  row('a', { merchant: '全家', item: '便當', amount: '89' }),
  row('b', { occurred_on: '2026-12-02', merchant: '麥當勞', amount: '159', tag_ids: ['t-late'] }),
  row('c', { occurred_on: '2026-11-30', note: '超市採買', amount: '25', currency: 'USD', selected: false }),
  row('d', { occurred_on: '2026-11-28', merchant: '全聯', amount: '79', selected: false, applicable: false, reason: '已作廢' }),
]

const event = (status = 'draft', r: BatchRow[] = rows()): EventDoc<{ finance: BatchView }> => ({
  id: 'e9',
  kind: 'batch_edit',
  status,
  occurred_on: '2026-12-06',
  note: '',
  payload: {
    finance: { target: 'expense_line', changes: { category_id: 'c-eat', add_tag_ids: ['t-out'], remove_tag_ids: ['t-late'] }, rows: r },
  },
})

const mountBody = async (ev = event(), editable = true) => {
  const w = mount(BatchEditBody, { props: { event: ev, editable } })
  await flushPromises()
  return w
}
const boxes = (w: Awaited<ReturnType<typeof mountBody>>) => w.findAll('[data-testid="batch-row"] input[type="checkbox"]')
const selectAll = (w: Awaited<ReturnType<typeof mountBody>>) => w.find('[data-testid="batch-all"] input[type="checkbox"]')

describe('BatchEditBody', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearNotice()
    routeCatalog()
  })

  it('顯示變更文字與分幣別的已選合計', async () => {
    const w = await mountBody(
      event('draft', [
        row('a', { amount: '12000' }),
        row('b', { amount: '340' }),
        row('c', { amount: '20.5', currency: 'USD' }),
        row('d', { amount: '4.5', currency: 'USD' }),
        row('e', { amount: '999', selected: false }),
      ]),
    )
    expect(w.text()).toContain('消費類型 → 生活／吃 ・ 加上標籤 外食 ・ 移除標籤 宵夜')
    expect(w.text()).toContain('已選合計 TWD 12,340 ・ USD 25.00')
  })

  it('每列顯示日期、商家／品項（皆空時顯示備註）、依幣別的金額、消費類型與標籤', async () => {
    const w = await mountBody()
    const r = w.findAll('[data-testid="batch-row"]')
    expect(r).toHaveLength(4)
    expect(r[0].text()).toContain('12/03')
    expect(r[0].text()).toContain('全家 · 便當')
    expect(r[0].text()).toContain('89')
    expect(r[0].text()).toContain('生活')
    expect(r[1].text()).toContain('麥當勞')
    expect(r[1].text()).toContain('#宵夜')
    expect(r[2].text()).toContain('超市採買')
    expect(r[2].text()).toContain('US$25')
  })

  it('不能套用的列顯示原因、勾選框停用', async () => {
    const w = await mountBody()
    const r = w.findAll('[data-testid="batch-row"]')
    expect(r[3].text()).toContain('已作廢')
    expect(boxes(w)[3].attributes('disabled')).toBeDefined()
    expect(boxes(w)[0].attributes('disabled')).toBeUndefined()
  })

  it('勾選即寫回：emit 的 finance 為 target、changes、candidates，勾選框維持資料的狀態', async () => {
    const w = await mountBody()
    const box = boxes(w)[2]
    ;(box.element as HTMLInputElement).checked = true
    await box.trigger('change')
    const sent = w.emitted('update')![0][0] as { finance: unknown }
    expect(sent.finance).toEqual({
      target: 'expense_line',
      changes: { category_id: 'c-eat', add_tag_ids: ['t-out'], remove_tag_ids: ['t-late'] },
      candidates: [
        { line_id: 'a', selected: true },
        { line_id: 'b', selected: true },
        { line_id: 'c', selected: true },
        { line_id: 'd', selected: false },
      ],
    })
    // 寫回成功前（或失敗時）勾選框跟著資料，不停在使用者點的狀態
    expect((boxes(w)[2].element as HTMLInputElement).checked).toBe(false)
  })

  it('不可編輯（寫回中）時所有勾選框停用', async () => {
    const w = await mountBody(event(), false)
    for (const b of boxes(w)) expect(b.attributes('disabled')).toBeDefined()
    expect(selectAll(w).attributes('disabled')).toBeDefined()
  })

  it('全選只影響可套用的列並寫回一次；全部已選時改為全不選', async () => {
    const w = await mountBody()
    expect((selectAll(w).element as HTMLInputElement).checked).toBe(false)
    await selectAll(w).trigger('change')
    const ev = w.emitted('update')!
    expect(ev).toHaveLength(1)
    expect((ev[0][0] as { finance: { candidates: unknown } }).finance.candidates).toEqual([
      { line_id: 'a', selected: true },
      { line_id: 'b', selected: true },
      { line_id: 'c', selected: true },
      { line_id: 'd', selected: false },
    ])

    const all = rows().map((r) => (r.applicable ? { ...r, selected: true } : r))
    await w.setProps({ event: event('draft', all) })
    expect((selectAll(w).element as HTMLInputElement).checked).toBe(true)
    await selectAll(w).trigger('change')
    expect((w.emitted('update')![1][0] as { finance: { candidates: { selected: boolean }[] } }).finance.candidates.map((c) => c.selected)).toEqual([
      false, false, false, false,
    ])
  })

  it('已確認：每列顯示原本 → 改為，沒有變化的列顯示未變更，不顯示原因', async () => {
    const w = await mountBody(
      event('confirmed', [
        row('a', {
          applicable: false,
          before: { category_id: 'c-life', tag_ids: ['t-late'] },
          after: { category_id: 'c-eat', tag_ids: ['t-out'] },
        }),
        row('b', { applicable: false, before: { category_id: 'c-eat', tag_ids: [] }, after: { category_id: 'c-eat', tag_ids: [] } }),
        row('c', { applicable: false, selected: false }),
      ]),
    )
    const r = w.findAll('[data-testid="batch-row"]')
    expect(r[0].text()).toContain('消費類型：生活 → 生活／吃')
    expect(r[0].text()).toContain('標籤：宵夜 → 外食')
    expect(r[1].text()).toContain('未變更')
    expect(r[2].text()).not.toContain('未變更')
    for (const b of boxes(w)) expect(b.attributes('disabled')).toBeDefined()
    expect(w.find('[data-testid="batch-all"]').exists()).toBe(false)
  })

  it('1,000 列以固定高度捲動區顯示', async () => {
    const many = Array.from({ length: 1000 }, (_, i) => row(String(i)))
    const w = await mountBody(event('draft', many))
    expect(w.findAll('[data-testid="batch-row"]')).toHaveLength(1000)
    expect(w.find('[data-testid="batch-list"]').classes()).toContain('scroll')
  })
})

describe('BatchEditBody 已刪除與目錄載入中', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
  })

  it('已刪除的列（沒有 category_id）只顯示原因，不顯示分類', async () => {
    routeCatalog()
    const gone = { ...row('z', { applicable: false, selected: false, reason: '已刪除', occurred_on: '', amount: '', currency: '' }) }
    delete (gone as Partial<BatchRow>).category_id
    const w = await mountBody(event('draft', [row('a'), gone]))
    const r = w.findAll('[data-testid="batch-row"]')[1]
    expect(r.find('.meta').text()).toBe('已刪除')
    expect(r.text()).not.toContain('未分類')
  })

  it('分類目錄載入前不顯示「未分類」或 id，變更文字等載入後才顯示', async () => {
    let release!: () => void
    const gate = new Promise<void>((res) => (release = res))
    apiMock.mockImplementation(async (_m: string, path: string) => {
      await gate
      return routeCatalogResult(path)
    })
    const w = await mountBody()
    expect(w.text()).not.toContain('未分類')
    expect(w.text()).not.toContain('c-eat')
    expect(w.text()).not.toContain('t-late')
    expect(w.find('.changes').exists()).toBe(false)
    release()
    await flushPromises()
    expect(w.text()).toContain('消費類型 → 生活／吃 ・ 加上標籤 外食 ・ 移除標籤 宵夜')
    expect(w.findAll('[data-testid="batch-row"]')[1].text()).toContain('#宵夜')
  })

  it('分類目錄載入失敗：名稱顯示「—」而非空白，全域提示一次', async () => {
    apiMock.mockImplementation(async (_m: string, path: string) => {
      if (path.startsWith('/v1/categories')) throw new ApiError(503, 'unavailable', '服務暫時無法使用')
      return routeCatalogResult(path)
    })
    const w = await mountBody()
    expect(w.find('.changes').text()).toBe('消費類型 → — ・ 加上標籤 — ・ 移除標籤 —')
    expect(w.findAll('[data-testid="batch-row"]')[0].text()).toContain('—')
    expect(w.text()).not.toContain('未分類')
    expect(notice.value).toBe('服務暫時無法使用')
  })
})
