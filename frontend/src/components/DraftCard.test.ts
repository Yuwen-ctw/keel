import { beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import DraftCard from './DraftCard.vue'
import ReapplyPrompt from './ReapplyPrompt.vue'
import { resetReapplyQueue } from '../lib/reapplyQueue'
import { ApiError } from '../lib/api'
import { resetCatalog } from '../lib/catalog'
import { bumpEvents } from '../lib/eventRevision'
import { cachedFood, forgetFoods } from '../lib/foodCache'

const expenseEvent = (status = 'draft') => ({
  id: 'e1',
  kind: 'general',
  status,
  occurred_on: '2026-11-19',
  note: '',
  source: { type: 'chat', ref: 'c1' },
  payload: {
    finance: {
      expenses: [
        { amount: '180', currency: 'TWD', merchant: '麥當勞', item: '午餐', note: '', category_id: 'cat1', tag_ids: [], budget_override_id: null },
      ],
    },
  },
})

type Handler = (method: string, body?: unknown) => unknown

function route(overrides: Record<string, Handler> = {}) {
  apiMock.mockImplementation(async (method: string, path: string, body?: unknown) => {
    const keys = Object.keys(overrides).sort((a, b) => b.length - a.length)
    for (const k of keys) if (path === k) return overrides[k](method, body)
    if (path.startsWith('/v1/categories?kind=expense'))
      return {
        items: [
          { id: 'cat1', kind: 'expense', name: '餐飲', parent_id: null, status: 'active', merged_into: null },
          { id: 'cat0', kind: 'expense', name: '生活', parent_id: null, status: 'active', merged_into: null },
          { id: 'cat2', kind: 'expense', name: '吃', parent_id: 'cat0', status: 'active', merged_into: null },
        ],
      }
    if (path.startsWith('/v1/categories?kind=budget'))
      return { items: [{ id: 'bud1', kind: 'budget', name: '日常', parent_id: null, status: 'active', merged_into: null }] }
    if (path.startsWith('/v1/categories?kind=income'))
      return { items: [{ id: 'inc1', kind: 'income', name: '薪資', parent_id: null, status: 'active', merged_into: null }] }
    if (path.startsWith('/v1/categories?kind=tag')) return { items: [] }
    if (path.startsWith('/v1/accounts'))
      return {
        items: [
          { id: 'acc-usd', name: '美股帳戶', currency: 'USD', status: 'active', type: 'brokerage' },
          { id: 'acc-twd', name: '玉山', currency: 'TWD', status: 'active' },
        ],
      }
    if (path === '/v1/instruments') return { items: [] }
    if (path.startsWith('/v1/events/summary')) return { count: 0, expense_totals: [] }
    throw new Error('unexpected ' + method + ' ' + path)
  })
}

// 全域詢問佇列在測試之間清空
beforeEach(() => resetReapplyQueue())

const mountCard = async (id = 'e1') => {
  const w = mount(DraftCard, { props: { eventId: id }, attachTo: document.body })
  // 每個測試結束都卸載，避免卡片與面板留在 body，影響之後的查詢與版本號遞增
  onTestFinished(() => w.unmount())
  await flushPromises()
  return w
}
type W = VueWrapper

const reset = () => {
  apiMock.mockReset()
  resetCatalog()
  document.body.innerHTML = ''
}
const generic = (id: string, finance: Record<string, unknown>, kind = 'general', over: Record<string, unknown> = {}) => ({
  id,
  kind,
  status: 'draft',
  occurred_on: '2026-11-19',
  note: '',
  source: { type: 'chat', ref: 'c1' },
  payload: { finance },
  ...over,
})
const rows = (w: W) => w.findAll('[data-testid="item-row"]')
const btn = (w: W, text: string) => w.findAll('button').find((b) => b.text() === text)
const editThisBtns = (w: W) => w.findAll('button').filter((b) => b.text() === '修改這一項')
// 展開所有列後的「修改這一項」
const expandedEditBtns = async (w: W) => {
  await expandAll(w)
  return editThisBtns(w)
}
// 展開第 i 列並按「修改這一項」
const editThis = async (w: W, i: number) => {
  const line = rows(w)[i].find('button.line')
  if (line.attributes('aria-expanded') === 'false') await line.trigger('click')
  await rows(w)[i].findAll('button').find((b) => b.text() === '修改這一項')!.trigger('click')
  await flushPromises()
}
// 展開所有可展開的列
const expandAll = async (w: W) => {
  for (const r of rows(w)) {
    const line = r.find('button.line')
    if (line.exists() && line.attributes('aria-expanded') === 'false') await line.trigger('click')
  }
}
const nut = (energy: string, protein = '10') => ({
  energy, protein, fat: '5', saturated_fat: '1', trans_fat: '0', carbohydrate: '40', sugar: '3', sodium: '200', fiber: '2',
})
const exp = (amount: string, over: Record<string, unknown> = {}) => ({
  amount, currency: 'TWD', merchant: '', item: '', note: '', category_id: 'cat1', tag_ids: [], budget_override_id: null, ...over,
})

describe('DraftCard 卡片版面（規格 5.1）', () => {
  beforeEach(reset)

  it('finance draft composition and rows collapse by default', async () => {
    route({
      '/v1/events/e1': () =>
        generic('e1', {
          expenses: [exp('180', { merchant: '麥當勞', item: '午餐' }), exp('60', { merchant: '全家' })],
          incomes: [{ amount: '500', currency: 'TWD', category_id: 'inc1', account_id: null, note: '' }],
        }),
    })
    const w = await mountCard()
    expect(w.find('.composition').text()).toBe('支出 2・收入 1')
    expect(rows(w)).toHaveLength(3)
    expect(rows(w).map((r) => r.find('.label').text())).toEqual(['支出', '支出', '收入'])
    expect(rows(w)[0].find('.main').text()).toBe('麥當勞 · 午餐')
    expect(rows(w)[0].find('.amount').text()).toBe('180')
    for (const r of rows(w)) expect(r.find('button.line').attributes('aria-expanded')).toBe('false')
    expect(w.find('.fields').exists()).toBe(false)
    await rows(w)[0].find('button.line').trigger('click')
    expect(rows(w)[0].find('.fields').text()).toContain('店家')
    expect(rows(w)[0].find('.fields').text()).toContain('分類')
    expect(rows(w)[1].find('.fields').exists()).toBe(false)
    await rows(w)[0].find('button.line').trigger('click')
    expect(rows(w)[0].find('.fields').exists()).toBe(false)
  })

  it('note under header for all kinds', async () => {
    const note = '整張卡片的說明'
    const events: Record<string, object> = {
      g1: generic('g1', { expenses: [exp('1')] }, 'general', { note }),
      a1: generic('a1', { amendments: [{ target: 'expense_line', target_id: 'x', action: 'void', set: {}, current: exp('1') }] }, 'amendment', { note }),
      m1: { id: 'm1', kind: 'meal', status: 'draft', occurred_on: '2026-11-26', note, payload: { diet: { entries: [] } } },
      s1: { id: 's1', kind: 'settings_change', status: 'draft', occurred_on: '2026-11-26', note, payload: { settings: { ops: [{ op: 'category_archive', id: 'cat1' }] } } },
      b1: { id: 'b1', kind: 'batch_edit', status: 'draft', occurred_on: '2026-11-26', note, payload: { finance: { target: 'expense_line', changes: {}, rows: [] } } },
    }
    route(Object.fromEntries(Object.entries(events).map(([id, e]) => [`/v1/events/${id}`, () => e])))
    for (const id of Object.keys(events)) {
      const w = await mountCard(id)
      const html = w.html()
      expect(w.find('.note').text(), id).toBe(note)
      // 備註在表頭之後、列與動作按鈕之前
      expect(html.indexOf('class="note"'), id).toBeGreaterThan(html.indexOf('class="head"'))
      if (w.find('.rows').exists()) expect(html.indexOf('class="note"'), id).toBeLessThan(html.indexOf('class="rows'))
      expect(html.indexOf('class="note"'), id).toBeLessThan(html.indexOf('class="actions"'))
      w.unmount()
    }
  })

  it('mixed currencies', async () => {
    route({
      '/v1/events/e1': () =>
        generic('e1', { expenses: [exp('12.50', { currency: 'USD', merchant: 'AWS' }), exp('180', { merchant: '麥當勞' })] }),
    })
    const w = await mountCard()
    expect(rows(w).map((r) => r.find('.amount').text())).toEqual(['US$12.50', '180'])
  })

  it('transfer two currencies', async () => {
    route({
      '/v1/events/e1': () =>
        generic('e1', {
          transfers: [{ from_account_id: 'acc-twd', to_account_id: 'acc-usd', amount_from: '32000', amount_to: '1000', fx_rate: '32', note: '' }],
        }),
    })
    const w = await mountCard()
    expect(rows(w)[0].find('.main').text()).toBe('玉山 → 美股帳戶')
    expect(rows(w)[0].find('.amount').text()).toBe('32,000 → US$1,000')
    expect(rows(w)[0].find('.meta').text()).toContain('匯率 32')
  })

  const salary = (allocation: string) =>
    generic(
      'p1',
      {
        incomes: [{ amount: '50000', currency: 'TWD', category_id: 'inc1', account_id: 'acc-twd', note: '' }],
        budget_entries: [{ budget_id: 'bud1', kind: 'allocation', amount: allocation, currency: 'TWD', note: '' }],
      },
      'salary',
    )

  // 依 R5：本任務以「相符」「不相符」兩份內容驗證頁尾；在彈窗改金額後即時變紅的流程測試在任務 11（修改彈窗）
  it('salary footer ok then mismatch after edit（相符與不相符兩份內容；修改後即時變紅見任務 11）', async () => {
    route({ '/v1/events/p1': () => salary('50000'), '/v1/events/p2': () => ({ ...salary('40000'), id: 'p2' }) })
    const ok = await mountCard('p1')
    const okLine = ok.find('[data-testid="card-footer"] .sum')
    expect(okLine.classes()).toContain('ok')
    expect(okLine.find('svg').exists()).toBe(true)
    expect(okLine.text()).toBe('預算分配合計 50,000 ／ 收入 50,000')
    const bad = await mountCard('p2')
    const badLine = bad.find('[data-testid="card-footer"] .sum')
    expect(badLine.classes()).toContain('bad')
    expect(badLine.text()).toBe('預算分配合計 40,000 ／ 收入 50,000 不相符')
  })

  it('salary per-currency lines', async () => {
    route({
      '/v1/events/p1': () =>
        generic(
          'p1',
          {
            incomes: [
              { amount: '50000', currency: 'TWD', category_id: 'inc1', account_id: 'acc-twd', note: '' },
              { amount: '1000', currency: 'USD', category_id: 'inc1', account_id: 'acc-usd', note: '' },
            ],
            budget_entries: [
              { budget_id: 'bud1', kind: 'allocation', amount: '50000', currency: 'TWD', note: '' },
              { budget_id: 'bud1', kind: 'allocation', amount: '900', currency: 'USD', note: '' },
            ],
          },
          'salary',
        ),
    })
    const w = await mountCard('p1')
    const lines = w.findAll('[data-testid="card-footer"] .sum')
    expect(lines.map((l) => l.text())).toEqual([
      '預算分配合計 50,000 ／ 收入 50,000',
      '預算分配合計 US$900 ／ 收入 US$1,000 不相符',
    ])
    expect(lines[0].classes()).toContain('ok')
    expect(lines[1].classes()).toContain('bad')
  })

  const target = (over: Record<string, unknown> = {}) => ({ ...exp('75', { merchant: '路易莎', item: '拿鐵' }), occurred_on: '2026-12-02', ...over })

  it('amendment rows show target, bold date, diffs, struck amount, void struck', async () => {
    route({
      '/v1/events/a1': () =>
        generic(
          'a1',
          {
            amendments: [
              { target: 'expense_line', target_id: 'x', action: 'update', set: { amount: '65' }, current: target() },
              { target: 'expense_line', target_id: 'y', action: 'update', set: { category_id: 'cat2' }, current: target({ merchant: '八方雲集', item: '鍋貼', amount: '120' }) },
              { target: 'expense_line', target_id: 'z', action: 'void', set: {}, current: target({ merchant: '便利商店', item: '', amount: '60' }) },
            ],
          },
          'amendment',
        ),
    })
    const w = await mountCard('a1')
    expect(w.find('.composition').text()).toBe('修改 2・作廢 1')
    const [a, b, c] = rows(w)
    expect(a.find('.label').text()).toBe('修改支出')
    expect(a.find('.main').text()).toBe('路易莎 · 拿鐵')
    expect(a.find('.meta strong').text()).toBe('12/02')
    expect(a.find('.amount del').text()).toBe('75')
    expect(a.find('.amount').text()).toMatch(/^75\s*65$/)
    expect(a.findAll('.diff')).toHaveLength(0)
    expect(b.find('.diff').text()).toMatch(/^分類\s*餐飲\s*→\s*生活／吃$/)
    expect(b.find('.diff del').text()).toBe('餐飲')
    expect(c.find('.label').text()).toBe('作廢支出')
    expect(c.classes()).toContain('struck')
    expect(c.find('del.main').text()).toBe('便利商店')
  })

  it('amendment missing target only removable', async () => {
    route({
      '/v1/events/a1': () =>
        generic(
          'a1',
          {
            amendments: [
              { target: 'expense_line', target_id: 'x', action: 'update', set: { amount: '65' } },
              { target: 'expense_line', target_id: 'y', action: 'update', set: { amount: '1' }, current: target() },
            ],
          },
          'amendment',
        ),
    })
    const w = await mountCard('a1')
    const missing = rows(w)[0]
    expect(missing.text()).toContain('找不到原紀錄')
    expect(missing.find('[aria-expanded]').exists()).toBe(false)
    await expandAll(w)
    expect(missing.find('.fields').exists()).toBe(false)
    // 只有可見的那一項有「修改這一項」；找不到原紀錄的項目只能在修改彈窗中移除（任務 11）
    expect(editThisBtns(w)).toHaveLength(1)
    expect(rows(w)[1].text()).toContain('修改這一項')
  })

  it('confirmed amendment uses before', async () => {
    route({
      '/v1/events/a1': () =>
        generic(
          'a1',
          {
            amendments: [
              { target: 'expense_line', target_id: 'x', action: 'update', set: { amount: '12' }, before: target({ amount: '10', currency: 'USD', merchant: '超商', item: '', occurred_on: '2026-11-30' }) },
            ],
          },
          'amendment',
          { status: 'confirmed' },
        ),
    })
    const w = await mountCard('a1')
    const r = rows(w)[0]
    expect(r.find('.main').text()).toBe('超商')
    expect(r.find('.meta strong').text()).toBe('11/30')
    expect(r.find('.amount del').text()).toBe('US$10')
    expect(r.find('.amount').text()).toMatch(/US\$10\s*US\$12/)
    await expandAll(w)
    expect(r.find('.fields').exists()).toBe(true)
    expect(editThisBtns(w)).toHaveLength(0)
  })

  it('meal badges info／warn／拆解 and footer', async () => {
    const cn = (energy: string) => ({ ...nut(energy, '1') })
    route({
      '/v1/events/m1': () => ({
        id: 'm1', kind: 'meal', status: 'draft', occurred_on: '2026-11-26', note: '', source: { type: 'chat', ref: 'c1' },
        payload: {
          diet: {
            entries: [
              { eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name: '豆漿', food_id: 'f1', food_name: '無糖豆漿', quantity: '2', unit: '杯', nutrients: nut('200', '14'), source: 'label', note: '' },
              { eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name: '牛肉麵', food_id: null, quantity: '1', unit: '碗', nutrients: nut('650', '30'), source: 'estimate', note: '' },
              {
                eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name: '炒高麗菜', food_id: null, quantity: null, unit: null, nutrients: cn('122.9'), source: 'breakdown', note: '',
                components: [
                  { id: 'c1', name: '高麗菜', food_id: 't1', food_name: '高麗菜', owner: 'tfda', quantity: '150', unit: 'g', nutrients: cn('34.5'), source: 'tfda' },
                  { id: 'c2', name: '沙拉油', food_id: null, food_name: null, owner: null, quantity: '10', unit: 'g', nutrients: cn('88.4'), source: 'estimate' },
                ],
              },
            ],
          },
        },
      }),
    })
    const w = await mountCard('m1')
    const [ref, est, dish] = rows(w)
    expect(ref.find('.meta .info').text()).toBe('引用 無糖豆漿')
    expect(est.find('.meta .warn').text()).toBe('模型估算')
    expect(dish.find('.meta').text()).toContain('拆解')
    expect(dish.find('.meta .warn').exists()).toBe(false)
    await dish.find('button.line').trigger('click')
    expect(dish.find('.fields').text()).toContain('高麗菜 150 g 34.5 kcal')
    expect(dish.find('.fields').text()).toContain('沙拉油 10 g 88.4 kcal')
    expect(w.find('[data-testid="card-footer"]').text()).toBe('合計 972.9 kcal ・ 蛋白質 45 g')
  })

  it('meal amendment quantity', async () => {
    const snap = (quantity: string, energy: string) => ({
      eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name: '牛肉麵', food_id: null, quantity, unit: '碗', note: '', nutrients: nut(energy, energy === '650' ? '30' : '60'), source: 'estimate',
    })
    route({
      '/v1/events/m2': () => ({
        id: 'm2', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-26', note: '',
        payload: { diet: { amendments: [{ target_id: 'a', set: { quantity: '2' }, current: snap('1', '650'), preview: snap('2', '1300') }] } },
      }),
    })
    const w = await mountCard('m2')
    const r = rows(w)[0]
    expect(r.find('.label').text()).toBe('修改飲食')
    expect(r.find('.main').text()).toBe('牛肉麵 2 碗')
    expect(r.find('.amount del').text()).toBe('650 kcal')
    expect(r.find('.amount').text()).toMatch(/650 kcal\s*1,300 kcal/)
    expect(r.findAll('.diff').map((d) => d.text())).toEqual([expect.stringMatching(/^份量\s*1 碗\s*→\s*2 碗$/)])
    await r.find('button.line').trigger('click')
    expect(r.find('.fields').text()).toContain('脂肪')
  })

  it('settings target diff', async () => {
    route({
      '/v1/events/s1': () => ({
        id: 's1', kind: 'settings_change', status: 'draft', occurred_on: '2026-11-27', note: '',
        payload: { settings: { ops: [{ op: 'nutrient_target_set', nutrient: 'energy', min: null, max: '2000' }], names: {}, before: { '0': { min: null, max: '2400' } } } },
      }),
    })
    const w = await mountCard('s1')
    expect(w.find('.composition').text()).toBe('營養門檻 1')
    expect(rows(w)[0].find('.diff').text()).toMatch(/^上限\s*2,400 kcal\s*→\s*2,000 kcal$/)
  })

  it('merge and archive no counts', async () => {
    route({
      '/v1/events/s1': () => ({
        id: 's1', kind: 'settings_change', status: 'draft', occurred_on: '2026-11-27', note: '',
        payload: { settings: { ops: [{ op: 'category_merge', id: 'cat1', into: 'cat2' }, { op: 'category_archive', id: 'cat0' }], names: { cat1: '餐飲', cat2: '生活／吃', cat0: '生活' } } },
      }),
    })
    const w = await mountCard('s1')
    expect(rows(w)[0].find('.main').text()).toBe('餐飲 → 生活／吃')
    expect(rows(w)[0].find('.meta').text()).toBe('原分類的紀錄改歸到合併後的分類')
    expect(rows(w)[1].find('.meta').text()).toBe('封存後不能再選，既有紀錄不變')
    expect(w.find('.rows').text()).not.toMatch(/\d+\s*(筆|個|項)/)
  })

  it('batch toggle updates diff and footer', async () => {
    const brow = (id: string, selected: boolean) => ({
      line_id: id, selected, occurred_on: '2026-12-03', merchant: id === 'a' ? '全家' : '7-11', item: '', note: '', amount: '89',
      currency: 'TWD', category_id: 'cat1', tag_ids: [], applicable: true,
    })
    let bSelected = false
    route({
      '/v1/events/b1': (m, body) => {
        if (m === 'PUT') {
          bSelected = (body as { payload: { finance: { candidates: { selected: boolean }[] } } }).payload.finance.candidates[1].selected
          return {}
        }
        return {
          id: 'b1', kind: 'batch_edit', status: 'draft', occurred_on: '2026-12-06', note: '', source: { type: 'chat', ref: 'c1' },
          payload: { finance: { target: 'expense_line', changes: { category_id: 'cat2' }, rows: [brow('a', true), brow('b', bSelected)] } },
        }
      },
    })
    const w = await mountCard('b1')
    const batchRows = () => w.findAll('[data-testid="batch-row"]')
    const footer = () => w.findAll('[data-testid="card-footer"] .sum').map((l) => l.text())
    expect(w.find('.composition').text()).toBe('分類 → 生活／吃')
    expect(batchRows()[0].find('.diff').text()).toMatch(/分類\s*餐飲\s*→\s*生活／吃/)
    expect(batchRows()[1].find('.diff').exists()).toBe(false)
    expect(footer()).toEqual(['已選 1 ／ 2 筆', '已選合計 89'])
    const box = batchRows()[1].find('input[type="checkbox"]')
    ;(box.element as HTMLInputElement).checked = true
    await box.trigger('change')
    await flushPromises()
    expect(bSelected).toBe(true)
    expect(batchRows()[1].find('.diff').text()).toMatch(/分類\s*餐飲\s*→\s*生活／吃/)
    expect(footer()).toEqual(['已選 2 ／ 2 筆', '已選合計 178'])
    expect(batchRows()[1].find('[aria-expanded]').exists()).toBe(false)
  })

  it('snapshot revision header and rows, no edit', async () => {
    route({
      '/v1/events/r1': () => ({
        id: 'r1', kind: 'snapshot_revision', status: 'draft', occurred_on: '2026-11-25', note: '月底餘額漏更新', source: { type: 'chat', ref: 'c1' },
        payload: {
          analytics: {
            date: '2026-10-31', before: { net_worth: '500.0000', items: [] }, after: { net_worth: '800', items: [] }, change: '300',
            diff: [
              { label: '國泰活存', account_id: 'acc-twd', before: '500.0000', after: '800', change: '300' },
              { label: '美股帳戶', account_id: 'acc-usd', before: null, after: '0', change: '0' },
            ],
          },
        },
      }),
    })
    const w = await mountCard('r1')
    expect(w.find('.title').text()).toBe('快照修正 · 10/31')
    expect(w.find('[data-testid="net-worth"]').text()).toBe('月底淨值 500 → 800（+300）')
    expect(rows(w)).toHaveLength(2)
    expect(rows(w)[0].find('.main').text()).toBe('國泰活存')
    expect(rows(w)[0].find('.amount').text()).toBe('+300')
    expect(rows(w)[0].find('.meta').text()).toBe('500 → 800')
    expect(w.find('[aria-expanded]').exists()).toBe(false)
    const labels = w.findAll('button').map((b) => b.text())
    expect(labels).toContain('確認更新')
    expect(labels).not.toContain('修改')
    expect(labels).not.toContain('修改這一項')
  })

  it('catalog loading shows …', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    route({
      '/v1/events/e1': () =>
        generic('e1', {
          expenses: [exp('180', { merchant: '麥當勞' })],
          incomes: [{ amount: '500', currency: 'TWD', category_id: 'inc1', account_id: 'acc-twd', note: '' }],
        }),
    })
    const inner = apiMock.getMockImplementation()!
    apiMock.mockImplementation(async (m: string, path: string, body?: unknown) => {
      if (path.startsWith('/v1/categories') || path.startsWith('/v1/accounts')) await gate
      return inner(m, path, body)
    })
    const w = await mountCard()
    expect(rows(w)[0].find('.meta').text()).toBe('…')
    expect(rows(w)[1].find('.main').text()).toBe('…')
    expect(rows(w)[1].find('.meta').text()).toBe('入帳 …')
    for (const id of ['cat1', 'inc1', 'acc-twd']) expect(w.text()).not.toContain(id)
    expect(w.text()).not.toContain('未分類')
    release()
    await flushPromises()
    expect(rows(w)[0].find('.meta').text()).toBe('餐飲')
    expect(rows(w)[1].find('.main').text()).toBe('薪資')
    expect(rows(w)[1].find('.meta').text()).toBe('入帳 玉山')
  })

  it('loading and failed event', async () => {
    route({
      '/v1/events/e1': () => new Promise(() => {}),
      '/v1/events/e2': () => {
        throw new ApiError(500, 'internal', '壞了')
      },
    })
    const loading = await mountCard('e1')
    expect(loading.text()).toBe('讀取中…')
    const failed = await mountCard('e2')
    expect(failed.text()).toBe('無法讀取事件')
  })

  it('busy disables confirm／edit／discard but rows still toggle', async () => {
    route({ '/v1/events/e1': () => expenseEvent(), '/v1/events/e1/confirm': () => new Promise(() => {}) })
    const w = await mountCard()
    await btn(w, '確認入帳')!.trigger('click')
    await flushPromises()
    for (const t of ['確認入帳', '修改', '捨棄']) expect(btn(w, t)!.attributes('disabled'), t).toBeDefined()
    await rows(w)[0].find('button.line').trigger('click')
    expect(rows(w)[0].find('button.line').attributes('aria-expanded')).toBe('true')
    expect(btn(w, '修改這一項')!.attributes('disabled')).toBeDefined()
    await rows(w)[0].find('button.line').trigger('click')
    expect(rows(w)[0].find('button.line').attributes('aria-expanded')).toBe('false')
  })
})

describe('DraftCard', () => {
  beforeEach(reset)

  it('連點確認兩次只呼叫一次 API', async () => {
    let confirmCalls = 0
    let release!: () => void
    route({
      '/v1/events/e1/confirm': () => {
        confirmCalls++
        return new Promise((r) => (release = () => r(undefined)))
      },
      '/v1/events/e1': () => expenseEvent(),
    })
    const w = await mountCard()
    const btn = () => w.findAll('button').find((b) => b.text() === '確認入帳')!
    await btn().trigger('click')
    await btn().trigger('click')
    expect(confirmCalls).toBe(1)
    expect(btn().attributes('disabled')).toBeDefined()
    release()
    await flushPromises()
  })

  it('API 回 conflict：重新讀取後顯示已入帳，沒有錯誤提示', async () => {
    let status = 'draft'
    route({
      '/v1/events/e1/confirm': () => {
        status = 'confirmed'
        throw new ApiError(409, 'conflict', '事件不是草稿')
      },
      '/v1/events/e1': () => expenseEvent(status),
    })
    const w = await mountCard()
    await w.findAll('button').find((b) => b.text() === '確認入帳')!.trigger('click')
    await flushPromises()
    expect(w.text()).toContain('已入帳')
    expect(w.text()).not.toContain('事件不是草稿')
    expect(w.find('[role="alert"]').exists()).toBe(false)
    expect(w.emitted('changed')).toBeTruthy()
  })

  it('conflict 但仍是草稿：顯示錯誤、卡片保留、不發出 changed', async () => {
    route({
      '/v1/events/e1/confirm': () => {
        throw new ApiError(409, 'conflict', '修改目標已被作廢，請重新提出修改')
      },
      '/v1/events/e1': () => expenseEvent('draft'),
    })
    const w = await mountCard()
    await w.findAll('button').find((b) => b.text() === '確認入帳')!.trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').text()).toContain('修改目標已被作廢')
    expect(w.text()).toContain('待確認')
    expect(w.emitted('changed')).toBeFalsy()
  })

  it('捨棄需在 Sheet 內二次確認', async () => {
    let discarded = 0
    route({
      '/v1/events/e1/discard': () => {
        discarded++
        return undefined
      },
      '/v1/events/e1': () => expenseEvent(),
    })
    const w = await mountCard()
    await w.findAll('button').find((b) => b.text() === '捨棄')!.trigger('click')
    await flushPromises()
    expect(discarded).toBe(0)
    const dialog = document.body.querySelector('[role="dialog"]')!
    expect(dialog).toBeTruthy()
    ;(Array.from(dialog.querySelectorAll('button')).find((b) => b.textContent === '確定捨棄') as HTMLElement).click()
    await flushPromises()
    expect(discarded).toBe(1)
    expect(w.emitted('changed')).toBeTruthy()
  })

  it('修改：整份替換並保留其他明細，欄位錯誤顯示在欄位下方', async () => {
    const ev = expenseEvent()
    ev.payload.finance.expenses.push({
      amount: '20',
      currency: 'TWD',
      merchant: 'B',
      item: '',
      note: '',
      category_id: 'cat1',
      tag_ids: [],
      budget_override_id: null,
    })
    let putBody: any
    let failOnce = true
    route({
      '/v1/events/e1': (method, body) => {
        if (method === 'PUT') {
          putBody = body
          if (failOnce) {
            failOnce = false
            throw new ApiError(400, 'invalid', '金額不得為 0', 'expenses[0].amount')
          }
        }
        return ev
      },
    })
    const w = await mountCard()
    await w.findAll('button').find((b) => b.text() === '修改')!.trigger('click')
    await flushPromises()
    const amount = document.body.querySelector('input[name="amount"]') as HTMLInputElement
    amount.value = '0'
    amount.dispatchEvent(new Event('input'))
    ;(document.body.querySelector('form') as HTMLFormElement).dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    expect(document.body.textContent).toContain('金額不得為 0')
    expect(putBody.payload.finance.expenses).toHaveLength(2)
    expect(putBody.payload.finance.expenses[0].amount).toBe('0')
    expect(putBody.payload.finance.expenses[1].merchant).toBe('B')
    amount.value = '200'
    amount.dispatchEvent(new Event('input'))
    ;(document.body.querySelector('form') as HTMLFormElement).dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    expect(w.emitted('changed')).toBeTruthy()
  })

  const putRoute = (id: string, event: () => unknown, onPut: (body: any) => void) =>
    route({
      [`/v1/events/${id}`]: (method, body) => {
        if (method === 'PUT') onPut(body)
        return event()
      },
    })
  const openEditSheet = async (w: ReturnType<typeof mount>) => {
    await w.findAll('button').find((b) => b.text() === '修改')!.trigger('click')
    await flushPromises()
  }
  const setInput = (name: string, value: string) => {
    const el = document.body.querySelector(`input[name="${name}"]`) as HTMLInputElement
    el.value = value
    el.dispatchEvent(new Event('input'))
  }
  const submitForm = async () => {
    ;(document.body.querySelector('form') as HTMLFormElement).dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
  }

  it('只有收入的草稿可修改：PUT 帶新金額與表單日期', async () => {
    let putBody: any
    putRoute('e11', () => generic('e11', { incomes: [{ amount: '50000', category_id: 'inc1', account_id: null, note: '' }] }), (b) => (putBody = b))
    const w = await mountCard('e11')
    await openEditSheet(w)
    setInput('amount', '52000')
    const date = document.body.querySelector('input[type="date"]') as HTMLInputElement
    expect(date.value).toBe('2026-11-19')
    date.value = '2026-11-20'
    date.dispatchEvent(new Event('input'))
    await submitForm()
    expect(putBody.payload.finance.incomes[0].amount).toBe('52000')
    expect(putBody.occurred_on).toBe('2026-11-20')
    expect(w.emitted('changed')).toBeTruthy()
  })

  it('投資交易草稿可修改數量', async () => {
    let putBody: any
    putRoute(
      'e12',
      () => generic('e12', { trades: [{ account_id: 'acc-usd', symbol: 'VT', quantity: '10', price: '98.5', fee: '', tax: '', note: '' }] }),
      (b) => (putBody = b),
    )
    const w = await mountCard('e12')
    await openEditSheet(w)
    setInput('quantity', '12')
    await submitForm()
    expect(putBody.payload.finance.trades[0].quantity).toBe('12')
    expect(putBody.payload.finance.trades[0].symbol).toBe('VT')
  })

  it('只有餘額的 general 草稿顯示修改並送出 PUT', async () => {
    let putBody: any
    putRoute('e13', () => generic('e13', { balances: [{ account_id: 'acc-twd', amount: '100' }] }), (b) => (putBody = b))
    const w = await mountCard('e13')
    await openEditSheet(w)
    expect(document.body.textContent).not.toContain('請在對話中請 AI 修改')
    setInput('amount', '250')
    await submitForm()
    expect(putBody.payload.finance.balances[0].amount).toBe('250')
    expect(putBody.payload.finance.balances[0].account_id).toBe('acc-twd')
    expect(w.emitted('changed')).toBeTruthy()
  })

  it('記帳列的「修改這一項」開啟修改並選到該筆明細', async () => {
    let putBody: any
    putRoute(
      'e14',
      () => generic('e14', { expenses: [exp('180', { merchant: '麥當勞' })], incomes: [{ amount: '500', currency: 'TWD', category_id: 'inc1', account_id: null, note: '' }] }),
      (b) => (putBody = b),
    )
    const w = await mountCard('e14')
    await editThis(w, 1)
    expect((document.body.querySelector('input[name="amount"]') as HTMLInputElement).value).toBe('500')
    setInput('amount', '600')
    await submitForm()
    expect(putBody.payload.finance.incomes[0].amount).toBe('600')
    expect(putBody.payload.finance.expenses[0].amount).toBe('180')
  })

  it('非草稿沒有「修改這一項」', async () => {
    route({ '/v1/events/e1': () => expenseEvent('confirmed') })
    const w = await mountCard()
    await expandAll(w)
    expect(rows(w)[0].find('.fields').exists()).toBe(true)
    expect(editThisBtns(w)).toHaveLength(0)
  })
})

describe('DraftCard 飲食', () => {
  beforeEach(reset)
  const mealEvent = (status = 'draft') => ({
    id: 'm1', kind: 'meal', status, occurred_on: '2026-11-26', note: '', source: { type: 'chat', ref: 'c1' },
    payload: { diet: {
      entries: [
        { eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name: '牛肉麵', food_id: null, food_ref: 'ref:n', food_name: '牛肉麵', quantity: '1', unit: '碗', nutrients: nut('650'), source: 'estimate', note: '' },
        { eaten_at: '2026-11-26T12:40:00+08:00', meal_tag: 'lunch', name: '豆漿', food_id: null, quantity: '1', unit: '杯', nutrients: nut('120'), source: 'label', note: '' },
      ],
      new_foods: [{ ref: 'n', save: true, food: { name: '牛肉麵', brand: '', base_amount: '1', base_unit: '碗', nutrients: nut('650') } }],
    } },
  })

  it('標題「飲食紀錄」，紀錄與新食品各一列，新食品列有「加入食品資料庫」', async () => {
    route({ '/v1/events/m1': () => mealEvent() })
    const w = await mountCard('m1')
    expect(w.find('.title').text()).toBe('飲食紀錄 · 11/26')
    expect(w.find('.composition').text()).toBe('飲食 2・新食品 1')
    expect(rows(w).map((r) => r.find('.label').text())).toEqual(['飲食', '飲食', '新食品'])
    expect(rows(w)[2].find('.check').text()).toBe('加入食品資料庫')
  })

  it('取消勾選新食品以 PUT 寫回整份 payload', async () => {
    let put: { payload: { diet: { new_foods: { save: boolean }[]; entries: unknown[] } } } | undefined
    route({
      '/v1/events/m1': (method, body) => {
        if (method === 'PUT') {
          put = body as typeof put
          return {}
        }
        return mealEvent()
      },
    })
    const w = await mountCard('m1')
    const box = rows(w)[2].find('.check input')
    ;(box.element as HTMLInputElement).checked = false
    await box.trigger('change')
    await flushPromises()
    expect(put!.payload.diet.new_foods[0].save).toBe(false)
    expect(put!.payload.diet.entries).toHaveLength(2)
  })

  it('已確認時新食品勾選停用，沒有「修改這一項」', async () => {
    route({ '/v1/events/m1': () => mealEvent('confirmed') })
    const w = await mountCard('m1')
    expect(rows(w)[2].find('.check input').attributes('disabled')).toBeDefined()
    await expandAll(w)
    expect(editThisBtns(w)).toHaveLength(0)
  })

  it('飲食紀錄的「修改這一項」開啟該筆紀錄的修改；新食品沒有（修改彈窗完成前）', async () => {
    route({ '/v1/events/m1': () => mealEvent() })
    const w = await mountCard('m1')
    await expandAll(w)
    expect(rows(w)[2].text()).not.toContain('修改這一項')
    await editThis(w, 1)
    expect((document.body.querySelector('select[aria-label="要修改的紀錄"]') as HTMLSelectElement).value).toBe('1')
    expect((document.body.querySelector('input[name="name"]') as HTMLInputElement).value).toBe('豆漿')
  })
})

const revisionEvent = (status = 'draft') => ({
  id: 'e3',
  kind: 'snapshot_revision',
  status,
  occurred_on: '2026-11-25',
  note: '月底餘額漏更新',
  source: { type: 'chat', ref: 'c1' },
  payload: {
    finance: { expenses: [], incomes: [], budget_entries: [], transfers: [], balances: [], trades: [], amendments: [] },
    analytics: {
      date: '2026-10-31',
      before: { net_worth: '500.0000', items: [] },
      after: { net_worth: '800', items: [] },
      change: '300',
      diff: [{ label: '國泰活存', account_id: 'acc-twd', before: '500.0000', after: '800', change: '300' }],
    },
  },
})

describe('DraftCard 快照修正', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    document.body.innerHTML = ''
  })

  it('按「確認更新」呼叫確認 API，之後顯示已更新', async () => {
    let confirmed = false
    route({
      '/v1/events/e3/confirm': () => {
        confirmed = true
        return revisionEvent('confirmed')
      },
      '/v1/events/e3': () => revisionEvent(confirmed ? 'confirmed' : 'draft'),
    })
    const w = await mountCard('e3')
    await w.findAll('button').find((b) => b.text() === '確認更新')!.trigger('click')
    await flushPromises()
    expect(confirmed).toBe(true)
    expect(w.text()).toContain('已更新')
    expect(w.emitted('changed')).toBeTruthy()
  })

  it('確認時資料已變動（conflict 且仍是草稿）：顯示錯誤訊息', async () => {
    route({
      '/v1/events/e3/confirm': () => {
        throw new ApiError(409, 'conflict', '草稿產生後資料有變動，請重新產生快照修正')
      },
      '/v1/events/e3': () => revisionEvent('draft'),
    })
    const w = await mountCard('e3')
    await w.findAll('button').find((b) => b.text() === '確認更新')!.trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').text()).toContain('請重新產生快照修正')
  })
})

const settingsEvent = (status = 'draft') => ({
  id: 'e4',
  kind: 'settings_change',
  status,
  occurred_on: '2026-11-27',
  note: '',
  source: { type: 'chat', ref: 'c1' },
  payload: {
    finance: { expenses: [], incomes: [], budget_entries: [], transfers: [], balances: [], trades: [], amendments: [] },
    settings: {
      ops: [
        { op: 'category_create', ref: 'n1', kind: 'expense', name: '外食', parent_id: 'cat1' },
        { op: 'budget_rule_create', effective_from: '2026-12-01', expense_category_id: 'ref:n1', budget_id: 'bud1' },
      ],
      names: { cat1: '餐飲', bud1: '生活費' },
      refs: {},
      applied: false,
    },
  },
})
describe('DraftCard 設定變更', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    document.body.innerHTML = ''
  })

  it('已確認的歷史指標變更顯示為已移除，沒有定義明細', async () => {
    const ev = settingsEvent('confirmed')
    ev.payload.settings.ops = [
      { op: 'metric_create', definition: { kind: 'ratio', name: '儲蓄率' } } as never,
      { op: 'category_rename', id: 'cat1', name: '飲食' } as never,
    ]
    route({ '/v1/events/e4': () => ev })
    const w = await mountCard('e4')
    expect(rows(w)[0].find('.main').text()).toBe('指標變更（此功能已移除）')
    expect(rows(w)[1].find('.main').text()).toBe('飲食')
    expect(rows(w)[1].find('.diff').text()).toMatch(/^名稱\s*餐飲\s*→\s*飲食$/)
    expect(w.text()).not.toContain('儲蓄率')
  })

  it('每個 op 一列，按鈕為確認套用，卡片層級沒有修改（修改在展開的列）', async () => {
    route({ '/v1/events/e4': () => settingsEvent() })
    const w = await mountCard('e4')
    expect(w.find('.title').text()).toBe('設定變更 · 11/27')
    expect(w.find('.composition').text()).toBe('新增分類 1・預算規則 1')
    expect(rows(w)[0].find('.main').text()).toBe('外食')
    expect(rows(w)[0].find('.meta').text()).toMatch(/支出分類\s*上層 餐飲/)
    expect(rows(w)[1].find('.main').text()).toBe('外食')
    expect(rows(w)[1].find('.amount').text()).toBe('生活費')
    expect(rows(w)[1].find('.meta').text()).toBe('自 2026-12-01 起')
    await expandAll(w)
    expect(editThisBtns(w)).toHaveLength(2)
    const labels = w.findAll('.actions button').map((b) => b.text())
    expect(labels).toContain('確認套用')
    expect(labels).not.toContain('修改')
    expect(labels).not.toContain('確認入帳')
  })

  it('確認成功後顯示已套用並重新載入分類清單', async () => {
    let confirmed = false
    let catCalls = 0
    route({
      '/v1/events/e4/confirm': () => {
        confirmed = true
        return settingsEvent('confirmed')
      },
      '/v1/events/e4': () => settingsEvent(confirmed ? 'confirmed' : 'draft'),
      '/v1/categories?kind=expense': () => {
        catCalls++
        return { items: [] }
      },
    })
    const w = await mountCard('e4')
    const before = catCalls
    await w.findAll('button').find((b) => b.text() === '確認套用')!.trigger('click')
    await flushPromises()
    expect(w.text()).toContain('已套用')
    expect(catCalls).toBe(before + 1)
  })

  it('確認失敗顯示後端訊息', async () => {
    route({
      '/v1/events/e4/confirm': () => {
        throw new ApiError(422, 'invalid', '分類「餐飲」已被封存')
      },
      '/v1/events/e4': () => settingsEvent(),
    })
    const w = await mountCard('e4')
    await w.findAll('button').find((b) => b.text() === '確認套用')!.trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').text()).toContain('分類「餐飲」已被封存')
  })

  const nut = { energy: '650', protein: '10', fat: '5', saturated_fat: '1', trans_fat: '0', carbohydrate: '40', sugar: '3', sodium: '200', fiber: '2' }

  it('飲食修改提案：標題「飲食修改提案」，卡片底部沒有修改按鈕', async () => {
    route({
      '/v1/events/m2': () => ({
        id: 'm2', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-26', note: '',
        payload: { diet: { amendments: [{ target_id: 'a', set: {}, current: { name: '牛肉麵', nutrients: nut }, preview: { name: '牛肉麵', nutrients: { ...nut, energy: '1300' } } }] } },
      }),
    })
    const w = await mountCard('m2')
    expect(w.find('.title').text()).toBe('飲食修改提案 · 11/26')
    expect(rows(w)[0].find('.amount').text()).toMatch(/650 kcal\s*1,300 kcal/)
    expect(w.find('.actions').text()).not.toContain('修改')
  })
  it('設定變更確認後，修改的食物有紀錄使用時逐一詢問；「更新」建立修改提案並顯示草稿卡片', async () => {
    let confirmed = false
    const foodEvent = () => ({
      id: 'e5', kind: 'settings_change', status: confirmed ? 'confirmed' : 'draft', occurred_on: '2026-11-27', note: '',
      source: { type: 'chat', ref: 'c1' },
      payload: { settings: { ops: [
        { op: 'food_update', id: 'f1', food: { name: '麵線' } },
        { op: 'food_update', id: 'f2', food: { name: '豆漿' } },
        { op: 'food_archive', id: 'f9' },
        { op: 'food_update', id: 'f3', food: { name: '蛋餅' } },
      ] } },
    })
    const usage: Record<string, number> = { f1: 2, f2: 0, f3: 1 }
    route({
      '/v1/events/e5/confirm': () => {
        confirmed = true
        return foodEvent()
      },
      '/v1/events/e5': () => foodEvent(),
      '/v1/diet/foods/f1/usage': () => ({ entries: usage.f1 }),
      '/v1/diet/foods/f2/usage': () => ({ entries: usage.f2 }),
      '/v1/diet/foods/f3/usage': () => ({ entries: usage.f3 }),
      '/v1/diet/foods/f3/reapply': () => ({ id: 'r3', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-27', note: '' }),
      '/v1/events/r3': () => ({
        id: 'r3', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-27', note: '',
        payload: { diet: { amendments: [{ target_id: 'a', set: {}, current: { name: '蛋餅', nutrients: nut }, preview: { name: '蛋餅', nutrients: nut } }] } },
      }),
    })
    const prompt = mount(ReapplyPrompt, { attachTo: document.body }) // 全域詢問視窗（正式環境在 AppShell）
    onTestFinished(() => prompt.unmount())
    const w = await mountCard('e5')
    expect(document.body.textContent).not.toContain('是否以新的營養數值更新')
    await w.findAll('button').find((b) => b.text() === '確認套用')!.trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('共有 2 筆紀錄使用此食物，是否以新的營養數值更新？')
    const btnText = (t: string) => [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === t)!
    btnText('不更新').click()
    await flushPromises()
    expect(document.body.textContent).toContain('共有 1 筆紀錄使用此食物，是否以新的營養數值更新？')
    btnText('更新').click()
    await flushPromises()
    const posts = apiMock.mock.calls.filter((c) => c[0] === 'POST').map((c) => c[1])
    expect(posts).toEqual(['/v1/events/e5/confirm', '/v1/diet/foods/f3/reapply'])
    expect(apiMock.mock.calls.some((c) => c[1] === '/v1/diet/foods/f9/usage')).toBe(false)
    expect(document.body.textContent).toContain('飲食修改提案')
  })

  it('設定變更確認後，修改的食物都沒有紀錄使用時不詢問', async () => {
    let confirmed = false
    const foodEvent = () => ({
      id: 'e6', kind: 'settings_change', status: confirmed ? 'confirmed' : 'draft', occurred_on: '2026-11-27', note: '',
      source: { type: 'chat', ref: 'c1' },
      payload: { settings: { ops: [{ op: 'food_update', id: 'f1', food: { name: '麵線' } }] } },
    })
    route({
      '/v1/events/e6/confirm': () => {
        confirmed = true
        return foodEvent()
      },
      '/v1/events/e6': () => foodEvent(),
      '/v1/diet/foods/f1/usage': () => ({ entries: 0 }),
    })
    const prompt = mount(ReapplyPrompt, { attachTo: document.body }) // 全域詢問視窗（正式環境在 AppShell）
    onTestFinished(() => prompt.unmount())
    const w = await mountCard('e6')
    await w.findAll('button').find((b) => b.text() === '確認套用')!.trigger('click')
    await flushPromises()
    expect(apiMock.mock.calls.some((c) => c[1] === '/v1/diet/foods/f1/usage')).toBe(true)
    expect(document.body.textContent).not.toContain('是否以新的營養數值更新')
  })
})

describe('DraftCard 設定變更的食品明細', () => {
  beforeEach(reset)
  const n = (energy: string) => ({ energy, protein: '', fat: '', saturated_fat: '', trans_fat: '', carbohydrate: '', sugar: '', sodium: '', fiber: '' })
  const foodBody = (energy: string) => ({
    kind: 'food', name: '餅乾', brand: '', base_amount: '100', base_unit: 'g', nutrients: n(energy),
    source: 'estimate', looked_up_at: null, units: [],
  })
  const stored = (energy: string) => ({ ...foodBody(energy), id: 'f1', owner: 'me', aliases: '', category: '', description: '', status: 'active', ingredients: [] })
  const ev = (id: string, status: string, op: object) => ({
    id, kind: 'settings_change', status, occurred_on: '2026-11-28', note: '',
    payload: { settings: { ops: [op] } },
  })
  const foodReads = () => apiMock.mock.calls.filter((c) => c[1] === '/v1/diet/foods/f1').length
  // 食品快取是模組層級的：每個測試前清掉 f1
  beforeEach(() => forgetFoods(['f1']))

  it('food_create 列上有每份熱量，展開列出營養素', async () => {
    route({ '/v1/events/s1': () => ev('s1', 'draft', { op: 'food_create', food: foodBody('350') }) })
    const w = await mountCard('s1')
    expect(rows(w)[0].find('.amount').text()).toBe('350 kcal')
    expect(rows(w)[0].find('.fields').exists()).toBe(false)
    await rows(w)[0].find('button.line').trigger('click')
    expect(rows(w)[0].find('.fields').text()).toContain('基準量')
  })

  it('food_update 讀到目前食品後列出差異', async () => {
    let resolve!: (v: unknown) => void
    route({
      '/v1/events/s2': () => ev('s2', 'draft', { op: 'food_update', id: 'f1', food: foodBody('400') }),
      '/v1/diet/foods/f1': () => new Promise((r) => (resolve = r)),
    })
    const w = await mountCard('s2')
    expect(rows(w)[0].find('.diff').exists()).toBe(false)
    resolve(stored('350'))
    await flushPromises()
    expect(rows(w)[0].find('.diff').text()).toMatch(/350.*→.*400/)
  })

  it('food_update 讀取失敗時只列新值；重新讀取事件時再讀一次食品', async () => {
    let fail = true
    route({
      '/v1/events/s3': () => ev('s3', 'draft', { op: 'food_update', id: 'f1', food: foodBody('400') }),
      '/v1/diet/foods/f1': () => {
        if (fail) throw new Error('boom')
        return stored('350')
      },
    })
    const w = await mountCard('s3')
    expect(cachedFood('f1')).toBeNull()
    expect(rows(w)[0].find('.amount').text()).toBe('400 kcal')
    expect(rows(w)[0].find('.diff').exists()).toBe(false)
    fail = false
    bumpEvents(['s3'])
    await flushPromises()
    expect(foodReads()).toBe(2)
    expect(rows(w)[0].find('.diff').text()).toMatch(/350.*→.*400/)
  })

  it('food_update 確認後清除該食品的快取，不再顯示舊→新', async () => {
    let status = 'draft'
    route({
      '/v1/events/s5': () => ev('s5', status, { op: 'food_update', id: 'f1', food: foodBody('400') }),
      '/v1/events/s5/confirm': () => {
        status = 'confirmed'
        return ev('s5', 'confirmed', { op: 'food_update', id: 'f1', food: foodBody('400') })
      },
      '/v1/diet/foods/f1': () => stored('350'),
    })
    const w = await mountCard('s5')
    expect(rows(w)[0].find('.diff').exists()).toBe(true)
    expect(cachedFood('f1')).toBeTruthy()
    await btn(w, '確認套用')!.trigger('click')
    await flushPromises()
    expect(cachedFood('f1')).toBeUndefined()
    expect(rows(w)[0].find('.diff').exists()).toBe(false)
    expect(rows(w)[0].find('.amount').text()).toBe('400 kcal')
  })

  it('已套用的 food_update 不讀取目前值', async () => {
    route({ '/v1/events/s4': () => ev('s4', 'confirmed', { op: 'food_update', id: 'f1', food: foodBody('400') }) })
    const w = await mountCard('s4')
    expect(foodReads()).toBe(0)
    expect(rows(w)[0].find('.amount').text()).toBe('400 kcal')
  })
})

describe('DraftCard 存成範本', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    document.body.innerHTML = ''
  })

  const saveBtn = (w: Awaited<ReturnType<typeof mountCard>>) => w.findAll('button').find((b) => b.text() === '存成範本')
  const field = (name: string) => document.body.querySelector(`input[name="${name}"]`) as HTMLInputElement
  const setField = async (name: string, v: string) => {
    const el = field(name)
    el.value = v
    el.dispatchEvent(new Event('input'))
    await flushPromises()
  }

  it('預設名稱、每月幾號、下次日期；改每幾個月會重算下次日期；送出後草稿不變', async () => {
    const posts: unknown[][] = []
    route({
      '/v1/events/e1': () => expenseEvent(),
      '/v1/recurring': (m, body) => {
        posts.push([m, '/v1/recurring', body])
        return { id: 't1' }
      },
    })
    const w = await mountCard()
    await saveBtn(w)!.trigger('click')
    await flushPromises()
    expect(field('name').value).toBe('麥當勞 · 午餐')
    expect(field('day_of_month').value).toBe('19')
    expect(field('next_on').value).toBe('2026-12-19')
    await setField('every_months', '3')
    expect(field('next_on').value).toBe('2027-02-19')
    ;(document.body.querySelector('form') as HTMLFormElement).dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    expect(posts).toEqual([
      ['POST', '/v1/recurring', { from_event_id: 'e1', name: '麥當勞 · 午餐', every_months: 3, day_of_month: 19, next_on: '2027-02-19' }],
    ])
    expect(document.body.querySelector('input[name="next_on"]')).toBeNull()
    expect(w.text()).toContain('待確認')
  })

  it('使用者改過下次日期後，不再自動重算', async () => {
    route({ '/v1/events/e1': () => expenseEvent() })
    const w = await mountCard()
    await saveBtn(w)!.trigger('click')
    await flushPromises()
    await setField('next_on', '2027-01-05')
    await setField('every_months', '2')
    expect(field('next_on').value).toBe('2027-01-05')
  })

  it('後端回 next_on 錯誤時顯示在下次日期欄且 Sheet 不關', async () => {
    route({
      '/v1/events/e1': () => expenseEvent(),
      '/v1/recurring': () => {
        throw new ApiError(422, 'invalid', '下次日期不可早於今天', 'next_on')
      },
    })
    const w = await mountCard()
    await saveBtn(w)!.trigger('click')
    await flushPromises()
    ;(document.body.querySelector('form') as HTMLFormElement).dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    expect(document.body.textContent).toContain('下次日期不可早於今天')
    expect(field('next_on')).not.toBeNull()
  })

  it('後端回 from_event_id 錯誤時顯示訊息且 Sheet 不關', async () => {
    route({
      '/v1/events/e1': () => expenseEvent(),
      '/v1/recurring': () => {
        throw new ApiError(422, 'invalid', '來源草稿已存成範本', 'from_event_id')
      },
    })
    const w = await mountCard()
    await saveBtn(w)!.trigger('click')
    await flushPromises()
    ;(document.body.querySelector('form') as HTMLFormElement).dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    expect(document.body.textContent).toContain('來源草稿已存成範本')
    expect(field('next_on')).not.toBeNull()
  })

  it('修改提案、已確認、飲食、含餘額的草稿沒有存成範本按鈕', async () => {
    route({
      '/v1/events/e2': () => generic('e2', { amendments: [{ target: 'expense_line', target_id: 'x', action: 'update', set: { amount: '1' }, current: exp('2') }] }, 'amendment'),
      '/v1/events/e1': () => expenseEvent('confirmed'),
      '/v1/events/m1': () => ({
        id: 'm1', kind: 'meal', status: 'draft', occurred_on: '2026-11-19', note: '', source: { type: 'chat', ref: 'c1' },
        payload: { diet: { entries: [] } },
      }),
      '/v1/events/b1': () => ({
        id: 'b1', kind: 'general', status: 'draft', occurred_on: '2026-11-19', note: '', source: { type: 'chat', ref: 'c1' },
        payload: { finance: { expenses: expenseEvent().payload.finance.expenses, balances: [{ account_id: 'acc-twd', amount: '100' }] } },
      }),
    })
    for (const id of ['e2', 'e1', 'm1', 'b1']) {
      const w = await mountCard(id)
      expect(saveBtn(w), id).toBeUndefined()
      w.unmount()
    }
  })
})

describe('DraftCard 設定變更逐項修改', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    document.body.innerHTML = ''
  })
  const ops = () => [
    { op: 'category_rename', id: 'cat1', name: '吃飯' },
    { op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'bud1', effective_from: '2026-12-01' },
  ]
  const settingsEv = (status = 'draft', list: object[] = ops()) => ({
    id: 'e5', kind: 'settings_change', status, occurred_on: '2026-11-27', note: '備註',
    source: { type: 'chat', ref: 'c1' },
    payload: { settings: { ops: list, names: { cat1: '餐飲', bud1: '生活費' }, refs: {}, applied: false } },
  })
  const puts = () => apiMock.mock.calls.filter((c) => c[0] === 'PUT')
  const bodyBtn = (t: string) =>
    [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === t) as HTMLButtonElement | undefined
  const sheetField = (label: string) =>
    [...document.body.querySelectorAll('.ff')].find((f) => f.querySelector('.lbl')?.textContent?.startsWith(label))!
  const setInput = async (el: Element, v: string) => {
    ;(el as HTMLInputElement).value = v
    el.dispatchEvent(new Event('input'))
    await flushPromises()
  }
  const sheetOpen = () => document.body.textContent?.includes('修改設定變更') ?? false

  it('修改分類名稱：PUT 的 settings 只含 ops，其他項原樣', async () => {
    let put: { kind: string; occurred_on: string; note: string; payload: { settings: unknown } } | undefined
    route({
      '/v1/events/e5': (m, body) => {
        if (m === 'PUT') {
          put = body as typeof put
          return {}
        }
        return settingsEv()
      },
    })
    const w = await mountCard('e5')
    expect(await expandedEditBtns(w)).toHaveLength(2)
    await editThis(w, 0)
    await flushPromises()
    expect(sheetOpen()).toBe(true)
    await setInput(sheetField('名稱').querySelector('input')!, '外食')
    bodyBtn('儲存')!.click()
    await flushPromises()
    expect(put!.kind).toBe('settings_change')
    expect(put!.note).toBe('備註')
    expect(put!.payload.settings).toEqual({ ops: [{ op: 'category_rename', id: 'cat1', name: '外食' }, ops()[1]] })
    expect(sheetOpen()).toBe(false)
  })

  it('移除一項：PUT 的 ops 只剩原第 2 項', async () => {
    route({ '/v1/events/e5': (m) => (m === 'PUT' ? {} : settingsEv()) })
    const w = await mountCard('e5')
    await editThis(w, 0)
    await flushPromises()
    bodyBtn('移除這一項')!.click()
    await flushPromises()
    bodyBtn('確定移除')!.click()
    await flushPromises()
    expect(puts()).toHaveLength(1)
    expect((puts()[0][2] as { payload: { settings: unknown } }).payload.settings).toEqual({ ops: [ops()[1]] })
  })

  it('含已移除功能（metric）的草稿沒有修改', async () => {
    route({ '/v1/events/e5': () => settingsEv('draft', [...ops(), { op: 'metric_add' }]) })
    const w = await mountCard('e5')
    expect(await expandedEditBtns(w)).toHaveLength(0)
  })

  it('已套用不可修改', async () => {
    route({ '/v1/events/e5': () => settingsEv('confirmed') })
    const w = await mountCard('e5')
    expect(await expandedEditBtns(w)).toHaveLength(0)
  })

  it('invalid：面板保留，其他項的錯誤標明項次', async () => {
    route({
      '/v1/events/e5': (m) => {
        if (m === 'PUT') throw new ApiError(422, 'invalid', '分類不存在', 'ops[1].budget_id')
        return settingsEv()
      },
    })
    const w = await mountCard('e5')
    await editThis(w, 0)
    await flushPromises()
    await setInput(sheetField('名稱').querySelector('input')!, '外食')
    bodyBtn('儲存')!.click()
    await flushPromises()
    expect(sheetOpen()).toBe(true)
    expect(document.body.querySelector('.top-err')!.textContent).toMatch(/^第 2 項（.+）：分類不存在$/)
    expect((sheetField('名稱').querySelector('input') as HTMLInputElement).value).toBe('外食')
  })

  it('conflict：重讀已套用時關閉面板並顯示已套用', async () => {
    let confirmed = false
    route({
      '/v1/events/e5': (m) => {
        if (m === 'PUT') {
          confirmed = true
          throw new ApiError(409, 'conflict', '草稿已確認')
        }
        return settingsEv(confirmed ? 'confirmed' : 'draft')
      },
    })
    const w = await mountCard('e5')
    await editThis(w, 0)
    await flushPromises()
    await setInput(sheetField('名稱').querySelector('input')!, '外食')
    bodyBtn('儲存')!.click()
    await flushPromises()
    expect(sheetOpen()).toBe(false)
    expect(w.text()).toContain('已套用')
    expect(w.emitted('changed')?.at(-1)).toEqual([{ id: 'e5', status: 'confirmed' }])
  })

  it('忙碌：儲存中確認套用、捨棄停用，連按儲存只送一次', async () => {
    let resolve!: (v: unknown) => void
    route({ '/v1/events/e5': (m) => (m === 'PUT' ? new Promise((r) => (resolve = r)) : settingsEv()) })
    const w = await mountCard('e5')
    await editThis(w, 0)
    await flushPromises()
    await setInput(sheetField('名稱').querySelector('input')!, '外食')
    const form = document.body.querySelector('.editor') as HTMLFormElement
    form.dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    form.dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    expect(puts()).toHaveLength(1)
    const card = (t: string) => w.findAll('button').find((b) => b.text() === t)!
    expect(card('確認套用').attributes('disabled')).toBeDefined()
    expect(card('捨棄').attributes('disabled')).toBeDefined()
    expect(bodyBtn('儲存')!.disabled).toBe(true)
    resolve({})
    await flushPromises()
    expect(card('確認套用').attributes('disabled')).toBeUndefined()
  })

  it('儲存中關閉面板無效，各列「修改」停用', async () => {
    let resolve!: (v: unknown) => void
    route({ '/v1/events/e5': (m) => (m === 'PUT' ? new Promise((r) => (resolve = r)) : settingsEv()) })
    const w = await mountCard('e5')
    await editThis(w, 0)
    await flushPromises()
    await setInput(sheetField('名稱').querySelector('input')!, '外食')
    bodyBtn('儲存')!.click()
    await flushPromises()
    ;(document.body.querySelector('button[aria-label="關閉"]') as HTMLButtonElement).click()
    await flushPromises()
    ;(document.body.querySelector('[data-testid="sheet-backdrop"]') as HTMLElement).click()
    await flushPromises()
    expect(sheetOpen()).toBe(true)
    for (const b of await expandedEditBtns(w)) expect(b.attributes('disabled')).toBeDefined()
    resolve({})
    await flushPromises()
    expect(sheetOpen()).toBe(false)
  })

  it('只有一項時面板沒有「移除這一項」', async () => {
    route({ '/v1/events/e5': () => settingsEv('draft', [ops()[0]]) })
    const w = await mountCard('e5')
    await editThis(w, 0)
    await flushPromises()
    expect(sheetOpen()).toBe(true)
    expect(bodyBtn('取消')).toBeDefined()
    expect(bodyBtn('移除這一項')).toBeUndefined()
  })

  it('修改 food_create（來源 web）後儲存：PUT 的 food.source 為 user，其他來源欄位保留', async () => {
    const createOp = {
      op: 'food_create', ref: 'a',
      food: {
        kind: 'food', name: '豆漿', brand: '', base_amount: '100', base_unit: 'ml',
        nutrients: { energy: '40', protein: '3', fat: '1', saturated_fat: '0', trans_fat: '0', carbohydrate: '2', sugar: '1', sodium: '10', fiber: '0' },
        source: 'web', looked_up_at: '2026-11-29T00:00:00Z', units: [],
      },
    }
    route({ '/v1/events/e5': (m) => (m === 'PUT' ? {} : settingsEv('draft', [createOp])) })
    const w = await mountCard('e5')
    await editThis(w, 0)
    await flushPromises()
    await setInput(sheetField('名稱').querySelector('input')!, '無糖豆漿')
    bodyBtn('儲存')!.click()
    await flushPromises()
    expect(puts()).toHaveLength(1)
    const sent = (puts()[0][2] as { payload: { settings: { ops: { food: Record<string, unknown> }[] } } }).payload.settings.ops[0]
    expect(sent.food).toMatchObject({
      name: '無糖豆漿', source: 'user', looked_up_at: '2026-11-29T00:00:00Z',
    })
  })

  it('確認進行中「修改」停用', async () => {
    route({
      '/v1/events/e5': () => settingsEv(),
      '/v1/events/e5/confirm': () => new Promise(() => {}),
    })
    const w = await mountCard('e5')
    await w.findAll('button').find((b) => b.text() === '確認套用')!.trigger('click')
    await flushPromises()
    expect((await expandedEditBtns(w))[0].attributes('disabled')).toBeDefined()
  })

  it('修改 food_update 後確認：照舊詢問是否套用到過去紀錄', async () => {
    const nut = { energy: '100', protein: '5', fat: '1', saturated_fat: '0', trans_fat: '0', carbohydrate: '20', sugar: '1', sodium: '50', fiber: '1' }
    const foodOp = (protein: string, lookup: boolean) => ({
      op: 'food_update', id: 'f1', ...(lookup ? { from_lookup: true } : {}),
      food: { kind: 'food', name: '豆漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: { ...nut, protein }, source: 'web', looked_up_at: null, units: [] },
    })
    let current = settingsEv('draft', [foodOp('5', true)])
    let put: { payload: { settings: { ops: Record<string, unknown>[] } } } | undefined
    route({
      '/v1/events/e5': (m, body) => {
        if (m === 'PUT') {
          put = body as typeof put
          current = settingsEv('draft', put!.payload.settings.ops)
          return {}
        }
        return current
      },
      '/v1/events/e5/confirm': () => {
        current = { ...current, status: 'confirmed' }
        return current
      },
      '/v1/diet/foods/f1/usage': () => ({ entries: 3 }),
    })
    const prompt = mount(ReapplyPrompt, { attachTo: document.body }) // 全域詢問視窗（正式環境在 AppShell）
    onTestFinished(() => prompt.unmount())
    const w = await mountCard('e5')
    await editThis(w, 0)
    await flushPromises()
    await setInput(document.body.querySelector('input[aria-label="蛋白質"]')!, '8')
    bodyBtn('儲存')!.click()
    await flushPromises()
    const op = put!.payload.settings.ops[0]
    expect(op).not.toHaveProperty('from_lookup')
    expect((op.food as { nutrients: { protein: string } }).nutrients.protein).toBe('8')
    await w.findAll('button').find((b) => b.text() === '確認套用')!.trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('共有 3 筆紀錄使用此食物，是否以新的營養數值更新？')
  })

  describe('移除一項的錯誤依原本的項次', () => {
    const nut = { energy: '40', protein: '3', fat: '1', saturated_fat: '0', trans_fat: '0', carbohydrate: '2', sugar: '1', sodium: '10', fiber: '0' }
    const foodOps = () => [
      {
        op: 'food_create', ref: 'a',
        food: { kind: 'food', name: '豆漿', brand: '', base_amount: '100', base_unit: 'ml', nutrients: nut, source: 'user', looked_up_at: null, units: [] },
      },
      {
        op: 'food_create', ref: 'b',
        food: {
          kind: 'recipe', name: '早餐', brand: '', base_amount: '1', base_unit: '份', nutrients: nut, source: 'user', looked_up_at: null, units: [],
          ingredients: [{ food_id: 'ref:a', quantity: '100', unit: 'ml' }],
        },
      },
    ]
    const removeFirst = async (list: object[], field: string) => {
      route({
        '/v1/events/e5': (m) => {
          if (m === 'PUT') throw new ApiError(422, 'invalid', '引用的項目不存在', field)
          return settingsEv('draft', list)
        },
      })
      const w = await mountCard('e5')
      await editThis(w, 0)
      await flushPromises()
      bodyBtn('移除這一項')!.click()
      await flushPromises()
      bodyBtn('確定移除')!.click()
      await flushPromises()
      return w
    }
    const alerts = () => [...document.body.querySelectorAll('[role="alert"]')].map((e) => e.textContent?.trim() ?? '')

    it('食品：移除被組合引用的食品，錯誤標明第 2 項，面板維持開啟、草稿不變', async () => {
      const w = await removeFirst(foodOps(), 'ops[0].food.ingredients[0].food_id')
      expect(sheetOpen()).toBe(true)
      expect(alerts().some((t) => /^第 2 項（.+）：引用的項目不存在$/.test(t))).toBe(true)
      expect(rows(w)).toHaveLength(2)
    })

    it('分類：移除被扣款規則引用的分類，上方顯示第 2 項的錯誤，面板維持開啟', async () => {
      const list = [
        { op: 'category_create', ref: 'a', kind: 'budget', name: '旅遊' },
        { op: 'budget_rule_create', expense_category_id: 'cat1', budget_id: 'ref:a', effective_from: '2026-12-01' },
      ]
      await removeFirst(list, 'ops[0].budget_id')
      expect(sheetOpen()).toBe(true)
      expect(document.body.querySelector('.top-err')!.textContent).toMatch(/^第 2 項（.+）：引用的項目不存在$/)
    })

    it('食品面板確認移除時不顯示「儲存」，取消確認後恢復', async () => {
      route({ '/v1/events/e5': () => settingsEv('draft', foodOps()) })
      const w = await mountCard('e5')
      await editThis(w, 0)
      await flushPromises()
      expect(bodyBtn('儲存')).toBeDefined()
      bodyBtn('移除這一項')!.click()
      await flushPromises()
      expect(bodyBtn('確定移除')).toBeDefined()
      expect(bodyBtn('儲存')).toBeUndefined()
      bodyBtn('取消')!.click()
      await flushPromises()
      expect(bodyBtn('儲存')).toBeDefined()
    })

    it('移除成功後展開狀態清空，不會讓遞補的項目展開', async () => {
      let current = settingsEv('draft', foodOps())
      route({
        '/v1/events/e5': (m, body) => {
          if (m === 'PUT') {
            current = settingsEv('draft', (body as { payload: { settings: { ops: object[] } } }).payload.settings.ops)
            return {}
          }
          return current
        },
      })
      const w = await mountCard('e5')
      await w.findAll('[data-testid="item-row"] button.line')[1].trigger('click')
      expect(w.findAll('[data-testid="item-row"] button.line')[1].attributes('aria-expanded')).toBe('true')
      await editThis(w, 0)
      await flushPromises()
      bodyBtn('移除這一項')!.click()
      await flushPromises()
      bodyBtn('確定移除')!.click()
      await flushPromises()
      // 原第 2 項遞補為第 1 項；舊的展開鍵不再留著
      expect(w.findAll('[data-testid="item-row"] button.line')).toHaveLength(1)
      expect(w.findAll('[data-testid="item-row"] button.line')[0].attributes('aria-expanded')).toBe('false')
      current = settingsEv('draft', foodOps())
      bumpEvents(['e5'])
      await flushPromises()
      expect(w.findAll('[data-testid="item-row"] button.line')[1].attributes('aria-expanded')).toBe('false')
    })
  })

  it('面板開啟中草稿被取代：關閉面板，不以舊內容儲存', async () => {
    let current = settingsEv()
    route({ '/v1/events/e5': (m) => (m === 'PUT' ? {} : current) })
    const w = await mountCard('e5')
    await editThis(w, 0)
    await flushPromises()
    expect(sheetOpen()).toBe(true)
    current = settingsEv('draft', [{ op: 'category_rename', id: 'cat1', name: '外食' }, ops()[1], { op: 'category_archive', id: 'cat1' }])
    bumpEvents(['e5'])
    await flushPromises()
    expect(sheetOpen()).toBe(false)
    expect(puts()).toHaveLength(0)
    expect(rows(w)).toHaveLength(3)
  })

  it('草稿重新讀取但內容相同時面板維持開啟', async () => {
    route({ '/v1/events/e5': () => settingsEv() })
    const w = await mountCard('e5')
    await editThis(w, 0)
    await flushPromises()
    bumpEvents(['e5'])
    await flushPromises()
    expect(sheetOpen()).toBe(true)
  })
})

describe('DraftCard 財務修改提案逐項修改', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    document.body.innerHTML = ''
  })
  const expCur = { amount: '350', currency: 'TWD', merchant: '麥當勞', item: '午餐', note: '', category_id: 'cat1', tag_ids: [], budget_override_id: null }
  const items = () => [
    { target: 'expense_line', target_id: 'x', action: 'update', set: { amount: '380' }, current: expCur, before: { amount: '1' } },
    { target: 'expense_line', target_id: 'y', action: 'void', set: {}, current: { amount: '60', merchant: '便利商店' } },
    { target: 'expense_line', target_id: 'z', action: 'update', set: { amount: '9' } },
  ]
  const amendEv = (status = 'draft', list: object[] = items()) => ({
    id: 'e7', kind: 'amendment', status, occurred_on: '2026-11-19', note: '備註',
    source: { type: 'chat', ref: 'c1' },
    payload: { finance: { amendments: list } },
  })
  const puts = () => apiMock.mock.calls.filter((c) => c[0] === 'PUT')
  const bodyBtn = (t: string) =>
    [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === t) as HTMLButtonElement | undefined
  const sheetOpen = () => document.body.textContent?.includes('修改提案項目') ?? false
  const setAmount = async (v: string) => {
    const el = document.body.querySelector('input[name="amount"]') as HTMLInputElement
    el.value = v
    el.dispatchEvent(new Event('input'))
    await flushPromises()
  }

  it('每一列有「修改」，卡片底部沒有；沒有 current 的列沒有', async () => {
    route({ '/v1/events/e7': () => amendEv() })
    const w = await mountCard('e7')
    expect(await expandedEditBtns(w)).toHaveLength(2)
    expect(w.find('.actions').text()).not.toContain('修改')
  })

  it('只剩一項作廢項目時沒有「修改這一項」（面板沒有可做的事）', async () => {
    route({ '/v1/events/e7': () => amendEv('draft', [items()[1]]) })
    const w = await mountCard('e7')
    expect(await expandedEditBtns(w)).toHaveLength(0)
    expect(rows(w)[0].find('.fields').exists()).toBe(true)
  })

  it('修改第 1 項：PUT 每項只有 target、target_id、action、set，只有第 1 項的 set 改變', async () => {
    route({ '/v1/events/e7': (m) => (m === 'PUT' ? {} : amendEv()) })
    const w = await mountCard('e7')
    await editThis(w, 0)
    await flushPromises()
    expect(sheetOpen()).toBe(true)
    await setAmount('400')
    bodyBtn('儲存')!.click()
    await flushPromises()
    const body = puts()[0][2] as { kind: string; note: string; payload: { finance: unknown } }
    expect(body.kind).toBe('amendment')
    expect(body.note).toBe('備註')
    expect(body.payload.finance).toEqual({
      amendments: [
        { target: 'expense_line', target_id: 'x', action: 'update', set: { amount: '400' } },
        { target: 'expense_line', target_id: 'y', action: 'void', set: {} },
        { target: 'expense_line', target_id: 'z', action: 'update', set: { amount: '9' } },
      ],
    })
    expect(sheetOpen()).toBe(false)
  })

  it('移除一項：PUT 的陣列少一項', async () => {
    route({ '/v1/events/e7': (m) => (m === 'PUT' ? {} : amendEv()) })
    const w = await mountCard('e7')
    await editThis(w, 0)
    await flushPromises()
    bodyBtn('移除這一項')!.click()
    await flushPromises()
    bodyBtn('確定移除')!.click()
    await flushPromises()
    const list = (puts()[0][2] as { payload: { finance: { amendments: { target_id: string }[] } } }).payload.finance.amendments
    expect(list.map((a) => a.target_id)).toEqual(['y', 'z'])
  })

  it('面板開啟或儲存中：確認入帳、捨棄停用；卡片確認中：列上「修改」停用', async () => {
    let resolve!: (v: unknown) => void
    route({ '/v1/events/e7': (m) => (m === 'PUT' ? new Promise((r) => (resolve = r)) : amendEv()) })
    const w = await mountCard('e7')
    await editThis(w, 0)
    await flushPromises()
    await setAmount('400')
    bodyBtn('儲存')!.click()
    await flushPromises()
    const card = (t: string) => w.findAll('button').find((b) => b.text() === t)!
    expect(card('確認入帳').attributes('disabled')).toBeDefined()
    expect(card('捨棄').attributes('disabled')).toBeDefined()
    resolve({})
    await flushPromises()
    expect(card('確認入帳').attributes('disabled')).toBeUndefined()
  })

  it('conflict 但仍是草稿：錯誤顯示在面板上方，面板保持開啟', async () => {
    route({
      '/v1/events/e7': (m) => {
        if (m === 'PUT') throw new ApiError(409, 'conflict', '提案目標已變動')
        return amendEv()
      },
    })
    const w = await mountCard('e7')
    await editThis(w, 0)
    await flushPromises()
    await setAmount('400')
    bodyBtn('儲存')!.click()
    await flushPromises()
    expect(sheetOpen()).toBe(true)
    expect(document.body.textContent).toContain('提案目標已變動')
    expect(w.text()).toContain('待確認')
  })

  it('確認進行中列上「修改」停用', async () => {
    route({ '/v1/events/e7': () => amendEv(), '/v1/events/e7/confirm': () => new Promise(() => {}) })
    const w = await mountCard('e7')
    await w.findAll('button').find((b) => b.text() === '確認入帳')!.trigger('click')
    await flushPromises()
    expect((await expandedEditBtns(w))[0].attributes('disabled')).toBeDefined()
  })

  it('conflict 且事件已確認：面板關閉、顯示已入帳', async () => {
    let confirmed = false
    route({
      '/v1/events/e7': (m) => {
        if (m === 'PUT') {
          confirmed = true
          throw new ApiError(409, 'conflict', '草稿已確認')
        }
        return amendEv(confirmed ? 'confirmed' : 'draft')
      },
    })
    const w = await mountCard('e7')
    await editThis(w, 0)
    await flushPromises()
    await setAmount('400')
    bodyBtn('儲存')!.click()
    await flushPromises()
    expect(sheetOpen()).toBe(false)
    expect(w.text()).toContain('已入帳')
  })
})

describe('DraftCard 飲食修改提案逐項修改', () => {
  const nut = { energy: '650', protein: '10', fat: '5', saturated_fat: '1', trans_fat: '0', carbohydrate: '40', sugar: '3', sodium: '200', fiber: '2' }
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    document.body.innerHTML = ''
  })
  const snap = (name: string, energy = '650') => ({
    eaten_at: '2026-11-26T12:30:00+08:00', meal_tag: 'lunch', name, quantity: '1', unit: '碗', note: '', nutrients: { ...nut, energy },
  })
  const items = () => [
    { target_id: 'a', set: { name: '雞肉麵' }, void: false, current: snap('牛肉麵'), preview: snap('雞肉麵') },
    { target_id: 'b', set: {}, void: true, current: snap('豆漿', '120'), preview: snap('豆漿', '120') },
    { target_id: 'c', set: { note: 'n' }, void: false, current: snap('飯糰'), preview: snap('飯糰') },
  ]
  const mealAmendEv = (list: object[] = items()) => ({
    id: 'm9', kind: 'meal_amendment', status: 'draft', occurred_on: '2026-11-26', note: '備註',
    source: { type: 'chat', ref: 'c1' },
    payload: { diet: { amendments: list } },
  })
  const puts = () => apiMock.mock.calls.filter((c) => c[0] === 'PUT')
  const bodyBtn = (t: string) =>
    [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === t) as HTMLButtonElement | undefined
  const sheetOpen = () => document.body.textContent?.includes('修改提案項目') ?? false

  it('飲食修改提案修改後 PUT payload.diet.amendments，每項只有 target_id、set、void', async () => {
    route({ '/v1/events/m9': (m) => (m === 'PUT' ? {} : mealAmendEv()) })
    const w = await mountCard('m9')
    await editThis(w, 0)
    await flushPromises()
    expect(sheetOpen()).toBe(true)
    const el = document.body.querySelector('input[name="name"]') as HTMLInputElement
    el.value = '豬肉麵'
    el.dispatchEvent(new Event('input'))
    await flushPromises()
    bodyBtn('儲存')!.click()
    await flushPromises()
    const body = puts()[0][2] as { kind: string; note: string; payload: { diet: unknown } }
    expect(body.kind).toBe('meal_amendment')
    expect(body.note).toBe('備註')
    expect(body.payload.diet).toEqual({
      amendments: [
        { target_id: 'a', set: { name: '豬肉麵' }, void: false },
        { target_id: 'b', set: {}, void: true },
        { target_id: 'c', set: { note: 'n' }, void: false },
      ],
    })
    expect(sheetOpen()).toBe(false)
  })

  it('移除一項', async () => {
    route({ '/v1/events/m9': (m) => (m === 'PUT' ? {} : mealAmendEv()) })
    const w = await mountCard('m9')
    await editThis(w, 0)
    await flushPromises()
    bodyBtn('移除這一項')!.click()
    await flushPromises()
    bodyBtn('確定移除')!.click()
    await flushPromises()
    const list = (puts()[0][2] as { payload: { diet: { amendments: { target_id: string }[] } } }).payload.diet.amendments
    expect(list.map((a) => a.target_id)).toEqual(['b', 'c'])
  })

  it('只剩一項時沒有移除這一項', async () => {
    route({ '/v1/events/m9': () => mealAmendEv([items()[0]]) })
    const w = await mountCard('m9')
    await editThis(w, 0)
    await flushPromises()
    expect(sheetOpen()).toBe(true)
    expect(bodyBtn('移除這一項')).toBeUndefined()
  })

  it('作廢項目只能移除', async () => {
    route({ '/v1/events/m9': (m) => (m === 'PUT' ? {} : mealAmendEv()) })
    const w = await mountCard('m9')
    await editThis(w, 1)
    await flushPromises()
    expect(document.body.querySelector('input[name="name"]')).toBeNull()
    expect(document.body.textContent).toContain('豆漿')
    expect(bodyBtn('儲存')).toBeUndefined()
    expect(bodyBtn('取消')).toBeDefined()
    bodyBtn('移除這一項')!.click()
    await flushPromises()
    bodyBtn('確定移除')!.click()
    await flushPromises()
    const list = (puts()[0][2] as { payload: { diet: { amendments: { target_id: string }[] } } }).payload.diet.amendments
    expect(list.map((a) => a.target_id)).toEqual(['a', 'c'])
  })

  it('卡片底部沒有修改', async () => {
    route({ '/v1/events/m9': () => mealAmendEv() })
    const w = await mountCard('m9')
    expect(await expandedEditBtns(w)).toHaveLength(3)
    expect(w.find('.actions').text()).not.toContain('修改')
  })

  it('沒有預覽的項目：有修改，面板只有摘要、取消與移除，沒有表單', async () => {
    const list = [{ target_id: 'a', set: { name: '雞肉麵' }, void: false, current: snap('牛肉麵') }, items()[2]]
    route({ '/v1/events/m9': (m) => (m === 'PUT' ? {} : mealAmendEv(list)) })
    const w = await mountCard('m9')
    await editThis(w, 0)
    await flushPromises()
    expect(sheetOpen()).toBe(true)
    expect(document.body.querySelector('input[name="name"]')).toBeNull()
    expect(bodyBtn('儲存')).toBeUndefined()
    expect(document.body.textContent).toContain('牛肉麵')
    expect(bodyBtn('取消')).toBeDefined()
    expect(bodyBtn('移除這一項')).toBeDefined()
  })

  it('確認進行中：列上「修改」停用而不是消失', async () => {
    route({ '/v1/events/m9': () => mealAmendEv(), '/v1/events/m9/confirm': () => new Promise(() => {}) })
    const w = await mountCard('m9')
    await w.findAll('button').find((b) => b.text() === '確認入帳')!.trigger('click')
    await flushPromises()
    expect(await expandedEditBtns(w)).toHaveLength(3)
    expect((await expandedEditBtns(w))[0].attributes('disabled')).toBeDefined()
  })
})

describe('DraftCard 批次修改', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    document.body.innerHTML = ''
  })

  const brow = (id: string, over: Record<string, unknown> = {}) => ({
    line_id: id,
    selected: true,
    occurred_on: '2026-12-03',
    merchant: '全家',
    item: '',
    note: '',
    amount: '89',
    currency: 'TWD',
    category_id: 'cat1',
    tag_ids: [],
    applicable: true,
    ...over,
  })
  const batchEv = (status = 'draft', rows = [brow('a'), brow('b'), brow('c', { selected: false })]) => ({
    id: 'b1',
    kind: 'batch_edit',
    status,
    occurred_on: '2026-12-06',
    note: '',
    source: { type: 'chat', ref: 'c1' },
    payload: { finance: { target: 'expense_line', changes: { category_id: 'cat1' }, rows } },
  })
  const btn = (w: Awaited<ReturnType<typeof mountCard>>, text: string) => w.findAll('button').find((b) => b.text() === text)!
  const boxes = (w: Awaited<ReturnType<typeof mountCard>>) => w.findAll('[data-testid="batch-row"] input[type="checkbox"]')
  const check = async (w: Awaited<ReturnType<typeof mountCard>>, i: number) => {
    const b = boxes(w)[i]
    ;(b.element as HTMLInputElement).checked = !(b.element as HTMLInputElement).checked
    await b.trigger('change')
  }

  it('標題「批次修改 · N 筆（已選 M）」，按鈕為確認套用，沒有修改與存成範本', async () => {
    route({ '/v1/events/b1': () => batchEv() })
    const w = await mountCard('b1')
    expect(w.find('.title').text()).toBe('批次修改 · 3 筆（已選 2）')
    expect(btn(w, '確認套用')).toBeDefined()
    expect(w.find('.actions').text()).not.toContain('修改')
    expect(w.find('.actions').text()).not.toContain('存成範本')
  })

  it('已套用：勾選框只顯示結果（停用），沒有全選', async () => {
    route({ '/v1/events/b1': () => batchEv('confirmed') })
    const w = await mountCard('b1')
    expect(boxes(w).map((b) => (b.element as HTMLInputElement).checked)).toEqual([true, true, false])
    for (const b of boxes(w)) expect(b.attributes('disabled')).toBeDefined()
    expect(w.find('[data-testid="batch-all"]').exists()).toBe(false)
  })

  it('載入中顯示載入狀態，不顯示空清單', async () => {
    route({ '/v1/events/b1': () => new Promise(() => {}) })
    const w = await mountCard('b1')
    expect(w.text()).toContain('讀取中')
    expect(w.find('[data-testid="batch-list"]').exists()).toBe(false)
  })

  it('勾選寫回中確認套用、捨棄停用；完成後重新讀取', async () => {
    let release!: () => void
    let selectedC = false
    route({
      '/v1/events/b1': (m, body) => {
        if (m === 'PUT') {
          selectedC = (body as { payload: { finance: { candidates: { selected: boolean }[] } } }).payload.finance.candidates[2].selected
          return new Promise((r) => (release = () => r({})))
        }
        return batchEv('draft', [brow('a'), brow('b'), brow('c', { selected: selectedC })])
      },
    })
    const w = await mountCard('b1')
    await check(w, 2)
    await flushPromises()
    const put = apiMock.mock.calls.find((c) => c[0] === 'PUT')!
    expect(put[2]).toMatchObject({ kind: 'batch_edit', payload: { finance: { target: 'expense_line', changes: { category_id: 'cat1' } } } })
    expect(btn(w, '確認套用').attributes('disabled')).toBeDefined()
    expect(btn(w, '捨棄').attributes('disabled')).toBeDefined()
    release()
    await flushPromises()
    expect(btn(w, '確認套用').attributes('disabled')).toBeUndefined()
    expect(w.find('.title').text()).toBe('批次修改 · 3 筆（已選 3）')
    expect((boxes(w)[2].element as HTMLInputElement).checked).toBe(true)
  })

  it('寫回失敗：勾選回復並在卡片內顯示錯誤', async () => {
    route({
      '/v1/events/b1': (m) => {
        if (m === 'PUT') throw new ApiError(422, 'invalid', '找不到這筆支出明細')
        return batchEv()
      },
    })
    const w = await mountCard('b1')
    await check(w, 0)
    await flushPromises()
    expect((boxes(w)[0].element as HTMLInputElement).checked).toBe(true)
    expect(w.find('[role="alert"]').text()).toContain('找不到這筆支出明細')
    expect(w.find('.title').text()).toBe('批次修改 · 3 筆（已選 2）')
  })

  it('確認時某列不能套用：重新讀取後該列標示原因，並顯示錯誤', async () => {
    let failed = false
    route({
      '/v1/events/b1/confirm': () => {
        failed = true
        throw new ApiError(422, 'invalid', '已作廢', 'candidates[1]')
      },
      '/v1/events/b1': () =>
        batchEv('draft', [brow('a'), failed ? brow('b', { selected: false, applicable: false, reason: '已作廢' }) : brow('b'), brow('c')]),
    })
    const w = await mountCard('b1')
    await btn(w, '確認套用').trigger('click')
    await flushPromises()
    expect(w.find('[role="alert"]').text()).toContain('已作廢')
    expect(w.findAll('[data-testid="batch-row"]')[1].text()).toContain('已作廢')
    expect(boxes(w)[1].attributes('disabled')).toBeDefined()
    expect(w.text()).toContain('待確認')
  })
})

describe('DraftCard 批次修改 conflict', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    document.body.innerHTML = ''
  })

  it('勾選寫回回 conflict：重新讀取顯示目前內容並顯示訊息', async () => {
    let status = 'draft'
    const ev = () => ({
      id: 'b2',
      kind: 'batch_edit',
      status,
      occurred_on: '2026-12-06',
      note: '',
      source: { type: 'chat', ref: 'c1' },
      payload: {
        finance: {
          target: 'expense_line',
          changes: { category_id: 'cat1' },
          rows: [{ line_id: 'a', selected: true, occurred_on: '2026-12-03', merchant: '全家', item: '', note: '', amount: '89', currency: 'TWD', category_id: 'cat1', tag_ids: [], applicable: status === 'draft' }],
        },
      },
    })
    route({
      '/v1/events/b2': (m) => {
        if (m === 'PUT') {
          status = 'confirmed'
          throw new ApiError(409, 'conflict', '事件不是草稿')
        }
        return ev()
      },
    })
    const w = await mountCard('b2')
    const gets = () => apiMock.mock.calls.filter((c) => c[0] === 'GET' && c[1] === '/v1/events/b2').length
    const before = gets()
    const box = w.find('[data-testid="batch-row"] input[type="checkbox"]')
    ;(box.element as HTMLInputElement).checked = false
    await box.trigger('change')
    await flushPromises()
    expect(gets()).toBe(before + 1)
    expect(w.text()).toContain('已套用')
    expect(w.find('[role="alert"]').text()).toContain('事件不是草稿')
    expect(w.find('.actions').exists()).toBe(false)
  })

  it('分類目錄載入前，支出草稿不顯示「未分類」', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    route({ '/v1/events/e1': () => expenseEvent() })
    const inner = apiMock.getMockImplementation()!
    apiMock.mockImplementation(async (m: string, path: string, body?: unknown) => {
      if (path.startsWith('/v1/categories')) await gate
      return inner(m, path, body)
    })
    const w = await mountCard()
    expect(w.text()).toContain('麥當勞')
    expect(w.text()).not.toContain('未分類')
    release()
    await flushPromises()
    expect(w.text()).toContain('餐飲')
  })
})
