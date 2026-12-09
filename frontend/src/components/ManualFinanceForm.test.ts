import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const apiMock = vi.fn()
vi.mock('../lib/api', async (orig) => ({
  ...(await orig<typeof import('../lib/api')>()),
  api: (...a: unknown[]) => apiMock(...a),
}))

import ManualFinanceForm, { type FinanceSnapshot } from './ManualFinanceForm.vue'
import { ApiError } from '../lib/api'
import { resetCatalog } from '../lib/catalog'
import { todayTaipei } from '../lib/dates'
import { useManualCreate } from '../lib/manualCreate'
import { clearNotice, notice } from '../lib/notice'

interface Setup {
  expenseCats?: unknown[]
  incomeCats?: unknown[]
  accounts?: unknown[]
  budgets?: unknown[]
  instruments?: unknown[]
  post?: (body: Record<string, unknown>) => unknown
  reports?: () => unknown
}

const bank = { id: 'a1', name: '玉山', currency: 'TWD', status: 'active', type: 'bank' }
const cash = { id: 'c1', name: '中信活存', currency: 'TWD', status: 'active', type: 'cash' }
const cashUsd = { id: 'c2', name: '美元活存', currency: 'USD', status: 'active', type: 'cash' }
const cashClosed = { id: 'c3', name: '舊活存', currency: 'TWD', status: 'closed', type: 'cash' }
const bal = (account_id: string, amount: string, as_of = '2026-12-01') => ({ account_id, amount, as_of })
const twBroker = { id: 't1', name: '台股證券', currency: 'TWD', status: 'active', type: 'brokerage' }
const usBroker = { id: 'u1', name: '美股證券', currency: 'USD', status: 'active', type: 'brokerage' }
const cat = (id: string, kind: string, name: string, extra: object = {}) => ({
  id, kind, name, parent_id: null, status: 'active', merged_into: null, ...extra,
})
const budgetTwd1 = cat('b1', 'budget', '生活', { currency: 'TWD' })
const budgetTwd2 = cat('b2', 'budget', '旅遊', { currency: 'TWD' })
const budgetUsd = cat('b3', 'budget', '美金', { currency: 'USD' })

let posted: Record<string, unknown>[] = []

function route(s: Setup = {}) {
  apiMock.mockImplementation(async (method: string, path: string, body?: Record<string, unknown>) => {
    if (method === 'POST' && path === '/v1/events/manual') {
      posted.push(body!)
      return s.post ? s.post(body!) : { created: true, event: {} }
    }
    if (path.startsWith('/v1/categories?kind=expense')) return { items: s.expenseCats ?? [cat('e1', 'expense', '餐飲')] }
    if (path.startsWith('/v1/categories?kind=income')) return { items: s.incomeCats ?? [cat('i1', 'income', '薪資')] }
    if (path.startsWith('/v1/categories?kind=tag')) return { items: [] }
    if (path.startsWith('/v1/categories?kind=budget')) return { items: s.budgets ?? [budgetTwd1, budgetTwd2, budgetUsd] }
    if (path.startsWith('/v1/accounts')) return { items: s.accounts ?? [bank, twBroker, usBroker] }
    if (path === '/v1/reports/accounts') return s.reports ? s.reports() : { accounts: [], excluded: {} }
    if (path === '/v1/instruments') return { items: s.instruments ?? [{ symbol: '0050', market: 'TW' }] }
    throw new Error('unexpected ' + path)
  })
}

async function mountForm(props: Record<string, unknown> = {}) {
  const manual = useManualCreate<FinanceSnapshot>()
  const w = mount(ManualFinanceForm, { props: { initialKind: 'expense', manual, ...props } })
  await flushPromises()
  return { w, manual }
}

const submit = async (w: ReturnType<typeof mount>) => {
  await w.find('form').trigger('submit')
  await flushPromises()
}
const finance = () => (posted[0].payload as { finance: Record<string, Record<string, unknown>[]> }).finance
const tab = (w: ReturnType<typeof mount>, label: string) =>
  w.findAll('.tab').find((t) => t.text() === label)!

describe('ManualFinanceForm', () => {
  beforeEach(() => {
    apiMock.mockReset()
    resetCatalog()
    clearNotice()
    posted = []
    route()
  })

  it('預設種類為 initial-kind，日期為今天', async () => {
    const { w } = await mountForm({ initialKind: 'income' })
    expect(tab(w, '收入').attributes('aria-pressed')).toBe('true')
    expect(w.find('select[name="category_id"]').exists()).toBe(true)
    expect(w.find('input[name="merchant"]').exists()).toBe(false)
    expect((w.find('input[name="occurred_on"]').element as HTMLInputElement).value).toBe(todayTaipei())
  })

  it('目錄已載入時再次掛載也能正常顯示（setup 同步 reseed）', async () => {
    const first = await mountForm()
    first.w.unmount()
    // 不重設目錄：第二次掛載時 ready 一開始就是 true
    const { w } = await mountForm()
    expect(w.find('input[name="amount"]').exists()).toBe(true)
    expect(w.find('[role="alert"]').exists()).toBe(false)
  })

  it('支出送出 payload 只有一筆 expenses，指定預算為 null', async () => {
    const { w } = await mountForm()
    await w.find('input[name="amount"]').setValue('180')
    await submit(w)
    expect(posted).toHaveLength(1)
    expect(posted[0]).toMatchObject({ kind: 'general', occurred_on: todayTaipei() })
    expect(Object.keys(finance())).toEqual(['expenses'])
    expect(finance().expenses).toEqual([
      {
        amount: '180', currency: 'TWD', category_id: 'e1', merchant: '', item: '', note: '',
        tag_ids: [], budget_override_id: null,
      },
    ])
  })

  it('收入、投資、分配各自送出正確的種類鍵', async () => {
    const { w } = await mountForm()
    await tab(w, '收入').trigger('click')
    await w.find('input[name="amount"]').setValue('1000')
    await submit(w)
    expect(Object.keys(finance())).toEqual(['incomes'])
    expect(finance().incomes[0]).toMatchObject({ amount: '1000', category_id: 'i1', account_id: null })

    posted = []
    await tab(w, '投資').trigger('click')
    await flushPromises()
    await w.find('input[name="symbol"]').setValue('0050')
    await w.find('input[name="quantity"]').setValue('10')
    await w.find('input[name="price"]').setValue('150')
    await submit(w)
    expect(Object.keys(finance())).toEqual(['trades'])
    expect(finance().trades[0]).toEqual({
      account_id: 't1', symbol: '0050', quantity: '10', price: '150', fee: '0', tax: '0', note: '',
    })

    posted = []
    await tab(w, '預算').trigger('click')
    await w.find('input[name="amount"]').setValue('500')
    await submit(w)
    expect(Object.keys(finance())).toEqual(['budget_entries'])
    expect(finance().budget_entries).toEqual([{ budget_id: 'b1', kind: 'allocation', amount: '500', note: '' }])
    expect(w.find('select[name="kind"]').exists()).toBe(false)

    posted = []
    await w.find('select[name="budget_kind"]').setValue('withdrawal')
    await w.find('input[name="amount"]').setValue('-200')
    await submit(w)
    expect(finance().budget_entries[0]).toMatchObject({ kind: 'withdrawal', amount: '-200' })
  })

  it('切換種類時清空已填內容', async () => {
    const { w } = await mountForm()
    await w.find('input[name="amount"]').setValue('180')
    await tab(w, '收入').trigger('click')
    await tab(w, '支出').trigger('click')
    expect((w.find('input[name="amount"]').element as HTMLInputElement).value).toBe('')
  })

  describe('預算移轉', () => {
    async function openMove() {
      const r = await mountForm()
      await tab(r.w, '預算').trigger('click')
      await r.w.find('select[name="budget_kind"]').setValue('move')
      return r
    }

    it('同幣別移轉送出 -x 與 +x 兩筆 move', async () => {
      const { w } = await openMove()
      await w.find('input[name="amount"]').setValue('300')
      await w.find('input[name="note"]').setValue('調整')
      await submit(w)
      expect(finance().budget_entries).toEqual([
        { budget_id: 'b1', kind: 'move', amount: '-300', note: '調整' },
        { budget_id: 'b2', kind: 'move', amount: '300', note: '調整' },
      ])
    })

    it('跨幣別移轉顯示兩個金額並各自帶入', async () => {
      const { w } = await openMove()
      await w.find('select[name="to"]').setValue('b3')
      expect(w.find('input[name="amount"]').exists()).toBe(false)
      await w.find('input[name="amount_from"]').setValue('3200')
      await w.find('input[name="amount_to"]').setValue('100')
      await submit(w)
      expect(finance().budget_entries).toEqual([
        { budget_id: 'b1', kind: 'move', amount: '-3200', note: '' },
        { budget_id: 'b3', kind: 'move', amount: '100', note: '' },
      ])
    })

    it('金額格式在本機檢查：+5 去掉加號，-5、abc 顯示在金額欄不送出', async () => {
      const { w } = await openMove()
      await w.find('input[name="amount"]').setValue('+5')
      await submit(w)
      expect(finance().budget_entries.map((e) => e.amount)).toEqual(['-5', '5'])
      for (const bad of ['-5', 'abc', '0', '5.']) {
        posted = []
        await w.find('input[name="amount"]').setValue(bad)
        await submit(w)
        expect(posted).toHaveLength(0)
        const input = w.find('input[name="amount"]')
        expect(input.attributes('aria-invalid')).toBe('true')
        expect(input.element.parentElement!.textContent).toContain('請輸入大於 0 的數字')
      }
    })

    it('從、到相同顯示錯誤不送出；空金額不送出', async () => {
      const { w } = await openMove()
      await submit(w)
      expect(posted).toHaveLength(0)
      expect(w.text()).toContain('請輸入金額')
      await w.find('input[name="amount"]').setValue('5')
      await w.find('select[name="to"]').setValue('b1')
      await submit(w)
      expect(posted).toHaveLength(0)
      expect(w.text()).toContain('請選擇不同的預算')
    })

    it('budget_entries[i] 的錯誤對到從、到與金額', async () => {
      route({ post: () => { throw new ApiError(400, 'invalid', '預算不存在', 'budget_entries[1].budget_id') } })
      const { w } = await openMove()
      await w.find('input[name="amount"]').setValue('5')
      await submit(w)
      expect(w.find('select[name="to"]').attributes('aria-invalid')).toBe('true')
      expect(w.find('select[name="to"]').element.parentElement!.textContent).toContain('預算不存在')
      expect(w.find('select[name="from"]').attributes('aria-invalid')).toBe('false')
    })
  })

  it('標的清單只在投資種類第一次選取時才載入', async () => {
    const { w } = await mountForm()
    const calls = () => apiMock.mock.calls.filter((c) => c[1] === '/v1/instruments').length
    expect(calls()).toBe(0)
    await tab(w, '收入').trigger('click')
    expect(calls()).toBe(0)
    await tab(w, '投資').trigger('click')
    await flushPromises()
    expect(calls()).toBe(1)
    await tab(w, '支出').trigger('click')
    await tab(w, '投資').trigger('click')
    expect(calls()).toBe(1)
  })

  it('代號不在列表才顯示名稱與類別', async () => {
    const { w } = await mountForm()
    await tab(w, '投資').trigger('click')
    await flushPromises()
    const symbol = w.find('input[name="symbol"]')
    await symbol.setValue(' 0050 ')
    expect(w.find('input[name="name"]').exists()).toBe(false)
    await symbol.setValue('2330')
    expect(w.find('input[name="name"]').exists()).toBe(true)
    expect(w.find('select[name="asset_class"]').exists()).toBe(true)
    await symbol.setValue('0050')
    expect(w.find('input[name="name"]').exists()).toBe(false)
    await w.find('select[name="account_id"]').setValue('u1')
    expect(w.find('input[name="name"]').exists()).toBe(true)
  })

  it('新標的必填名稱與類別，送出帶 name、asset_class', async () => {
    const { w } = await mountForm()
    await tab(w, '投資').trigger('click')
    await flushPromises()
    await w.find('input[name="symbol"]').setValue('2330')
    await w.find('input[name="quantity"]').setValue('1')
    await w.find('input[name="price"]').setValue('900')
    await submit(w)
    expect(posted).toHaveLength(0)
    expect(w.text()).toContain('請輸入名稱')
    expect(w.text()).toContain('請選擇類別')
    await w.find('input[name="name"]').setValue('台積電')
    await w.find('select[name="asset_class"]').setValue('equity')
    await submit(w)
    expect(finance().trades[0]).toMatchObject({ symbol: '2330', name: '台積電', asset_class: 'equity' })
  })

  describe('錯誤對應', () => {
    it('expenses[0].amount 顯示在金額欄', async () => {
      route({ post: () => { throw new ApiError(400, 'invalid', '金額必須大於 0', 'expenses[0].amount') } })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('0')
      await submit(w)
      const input = w.find('input[name="amount"]')
      expect(input.attributes('aria-invalid')).toBe('true')
      expect(input.element.closest('.field')!.textContent).toContain('金額必須大於 0')
    })

    it('budget_entries 合計錯誤顯示在上方', async () => {
      route({ post: () => { throw new ApiError(400, 'invalid', '移轉合計必須為 0', 'budget_entries') } })
      const { w } = await mountForm()
      await tab(w, '預算').trigger('click')
      await w.find('select[name="budget_kind"]').setValue('move')
      await w.find('input[name="amount"]').setValue('5')
      await submit(w)
      const alert = w.find('.manual > p[role="alert"]')
      expect(alert.text()).toBe('移轉合計必須為 0')
    })

    it('occurred_on 錯誤顯示在日期欄', async () => {
      route({ post: () => { throw new ApiError(400, 'invalid', '日期不正確', 'occurred_on') } })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('5')
      await submit(w)
      const date = w.find('input[name="occurred_on"]')
      expect(date.attributes('aria-invalid')).toBe('true')
      expect(date.element.parentElement!.textContent).toContain('日期不正確')
    })

    it('儲存中面板關閉（表單卸載）後被拒絕：以通知顯示錯誤', async () => {
      let reject!: (e: unknown) => void
      route({ post: () => new Promise((_, r) => (reject = r)) })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('5')
      await w.find('form').trigger('submit')
      await flushPromises()
      w.unmount()
      reject(new ApiError(400, 'invalid', '金額不正確', 'amount'))
      await flushPromises()
      expect(notice.value).toBe('金額不正確')
    })

    it('非表單錯誤以通知顯示並保留內容', async () => {
      route({ post: () => { throw new ApiError(500, 'internal', '伺服器忙碌') } })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('5')
      await submit(w)
      expect(notice.value).toBe('伺服器忙碌')
      expect((w.find('input[name="amount"]').element as HTMLInputElement).value).toBe('5')
      expect(w.emitted('saved')).toBeUndefined()
    })
  })

  describe('狀態組合', () => {
    it('沒有證券帳戶時投資無法儲存', async () => {
      route({ accounts: [bank] })
      const { w } = await mountForm()
      await tab(w, '投資').trigger('click')
      expect(w.text()).toContain('沒有證券帳戶')
      expect(w.find('form').exists()).toBe(false)
      const save = w.findAll('button').find((b) => b.text() === '儲存')!
      expect(save.attributes('disabled')).toBeDefined()
      expect(save.attributes('type')).toBe('button')
    })

    it('沒有可用的支出分類時支出無法儲存（封存的不算）', async () => {
      route({ expenseCats: [cat('e9', 'expense', '舊分類', { status: 'archived' })] })
      const { w } = await mountForm()
      expect(w.text()).toContain('沒有支出分類')
      expect(w.find('form').exists()).toBe(false)
      expect(w.findAll('button').find((b) => b.text() === '儲存')!.attributes('disabled')).toBeDefined()
      expect(posted).toHaveLength(0)
    })

    it('沒有可用的收入分類時收入無法儲存（封存的不算）', async () => {
      route({ incomeCats: [cat('i9', 'income', '舊收入', { status: 'archived' })] })
      const { w } = await mountForm({ initialKind: 'income' })
      expect(w.text()).toContain('沒有收入分類')
      expect(w.find('form').exists()).toBe(false)
      expect(w.findAll('button').find((b) => b.text() === '儲存')!.attributes('disabled')).toBeDefined()
      // 其他種類不受影響
      await tab(w, '支出').trigger('click')
      expect(w.find('form').exists()).toBe(true)
    })

    it('沒有預算時預算區塊顯示沒有預算；少於兩個時移轉停用', async () => {
      route({ budgets: [] })
      let r = await mountForm()
      await tab(r.w, '預算').trigger('click')
      expect(r.w.text()).toContain('沒有預算')
      expect(r.w.findAll('button').find((b) => b.text() === '儲存')!.attributes('disabled')).toBeDefined()

      resetCatalog()
      route({ budgets: [budgetTwd1] })
      r = await mountForm()
      await tab(r.w, '預算').trigger('click')
      const move = r.w.find('select[name="budget_kind"] option[value="move"]')
      expect(move.attributes('disabled')).toBeDefined()
    })

    it('載入中顯示載入中且不渲染表單；失敗顯示錯誤與重試', async () => {
      let fail = true
      apiMock.mockImplementation(async (_m: string, path: string) => {
        if (path.startsWith('/v1/accounts') && fail) throw new ApiError(500, 'internal', '載入失敗')
        if (path.startsWith('/v1/categories?kind=expense')) return { items: [cat('e1', 'expense', '餐飲')] }
        if (path.startsWith('/v1/categories')) return { items: [] }
        if (path.startsWith('/v1/accounts')) return { items: [bank] }
        return { items: [] }
      })
      const manual = useManualCreate<FinanceSnapshot>()
      const w = mount(ManualFinanceForm, { props: { initialKind: 'expense', manual } })
      expect(w.text()).toContain('載入中…')
      expect(w.find('form').exists()).toBe(false)
      await w.findAll('button').find((b) => b.text() === '取消')!.trigger('click')
      expect(w.emitted('cancel')).toHaveLength(1)
      await flushPromises()
      expect(w.text()).toContain('載入失敗')
      await w.findAll('button').find((b) => b.text() === '取消')!.trigger('click')
      expect(w.emitted('cancel')).toHaveLength(2)
      expect(w.find('form').exists()).toBe(false)
      fail = false
      await w.findAll('button').find((b) => b.text() === '重試')!.trigger('click')
      await flushPromises()
      expect(w.find('form').exists()).toBe(true)
    })

    it('儲存中按鈕停用、不重複送出', async () => {
      let release!: () => void
      route({ post: () => new Promise((r) => { release = () => r({ created: true, event: {} }) }) })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('5')
      await w.find('form').trigger('submit')
      await flushPromises()
      await w.find('form').trigger('submit')
      expect(posted).toHaveLength(1)
      expect(w.find('button[type="submit"]').attributes('disabled')).toBeDefined()
      expect(tab(w, '收入').attributes('disabled')).toBeDefined()
      release()
      await flushPromises()
      expect(w.emitted('saved')).toHaveLength(1)
    })

    it('成功後 emit saved 帶種類', async () => {
      const { w } = await mountForm()
      await tab(w, '預算').trigger('click')
      await w.find('input[name="amount"]').setValue('5')
      await submit(w)
      expect(w.emitted('saved')![0]).toEqual(['budget'])
    })

    it('stale 時提示並 emit saved', async () => {
      let n = 0
      route({
        post: () => {
          if (++n === 1) throw new ApiError(0, 'internal', '連線失敗')
          return { created: false, event: {} }
        },
      })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('5')
      await submit(w)
      expect(w.emitted('saved')).toBeUndefined()
      await w.find('input[name="amount"]').setValue('6')
      await submit(w)
      expect(notice.value).toBe('上一次的內容已儲存，請在紀錄上修改')
      expect(w.emitted('saved')![0]).toEqual(['expense'])
    })

    it('回應遺失後重開，從 restore 還原種類、日期與內容', async () => {
      route({ post: () => { throw new ApiError(0, 'internal', '連線失敗') } })
      const first = await mountForm()
      await first.w.find('input[name="occurred_on"]').setValue('2026-01-05')
      await tab(first.w, '預算').trigger('click')
      await first.w.find('select[name="budget_kind"]').setValue('move')
      await first.w.find('input[name="amount"]').setValue('300')
      await submit(first.w)
      expect(first.manual.restore.value).not.toBeNull()

      const w = mount(ManualFinanceForm, { props: { initialKind: 'expense', manual: first.manual } })
      await flushPromises()
      expect(tab(w, '預算').attributes('aria-pressed')).toBe('true')
      expect((w.find('input[name="occurred_on"]').element as HTMLInputElement).value).toBe('2026-01-05')
      expect((w.find('select[name="budget_kind"]').element as HTMLSelectElement).value).toBe('move')
      expect((w.find('input[name="amount"]').element as HTMLInputElement).value).toBe('300')
    })
  })

  describe('扣款帳戶', () => {
    const accts = [bank, cash, cashUsd, cashClosed, twBroker]
    const deduct = (w: ReturnType<typeof mount>) => w.find('select[name="deduct_account"]')
    const reports = (...a: unknown[]) => () => ({ accounts: a, excluded: {} })

    it('選了扣款帳戶時一併送出扣款快照', async () => {
      route({ accounts: accts, reports: reports(bal('c1', '52300')) })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('2500')
      await deduct(w).setValue('c1')
      await submit(w)
      expect(finance()).toEqual({
        expenses: [expect.objectContaining({ amount: '2500', currency: 'TWD' })],
        balances: [{ account_id: 'c1', delta: '-2500' }],
      })
    })

    it('不扣款時不送 balances', async () => {
      route({ accounts: accts })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('100')
      await submit(w)
      expect(Object.keys(finance())).toEqual(['expenses'])
    })

    it('只列啟用中、同幣別的現金帳戶', async () => {
      route({ accounts: accts })
      const { w } = await mountForm()
      expect(deduct(w).findAll('option').map((o) => o.text())).toEqual(['不扣款', '中信活存'])
    })

    it('幣別改變時清空不符的扣款帳戶', async () => {
      route({ accounts: accts })
      const { w } = await mountForm()
      await deduct(w).setValue('c1')
      await w.find('select[name="currency"]').setValue('USD')
      await flushPromises()
      expect((deduct(w).element as HTMLSelectElement).value).toBe('')
      expect(deduct(w).findAll('option').map((o) => o.text())).toEqual(['不扣款', '美元活存'])
    })

    it('顯示扣款預覽，餘額載入中時不顯示', async () => {
      let resolve!: (v: unknown) => void
      const gate = new Promise((r) => { resolve = r })
      route({ accounts: accts, reports: () => gate })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('2500')
      await deduct(w).setValue('c1')
      expect(w.find('.preview').exists()).toBe(false)
      expect(w.text()).not.toContain('→')
      resolve({ accounts: [bal('c1', '52300')], excluded: {} })
      await flushPromises()
      expect(w.find('.preview').text()).toBe('中信活存 52,300 → 49,800')
    })

    it('帳戶沒有餘額時原本顯示無', async () => {
      route({ accounts: accts, reports: reports(bal('c1', '0', '')) })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('2500')
      await deduct(w).setValue('c1')
      expect(w.find('.preview').text()).toBe('中信活存 無 → −2,500')
      expect(w.find('.preview').classes()).toContain('neg')
    })

    it('扣款後為負數時預覽以警示色顯示', async () => {
      route({ accounts: accts, reports: reports(bal('c1', '1000')) })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('2500')
      await deduct(w).setValue('c1')
      expect(w.find('.preview').text()).toBe('中信活存 1,000 → −1,500')
      expect(w.find('.preview').classes()).toContain('neg')
      await w.find('input[name="amount"]').setValue('500')
      expect(w.find('.preview').classes()).not.toContain('neg')
    })

    it('balances[0] 的錯誤顯示在扣款帳戶欄位', async () => {
      route({
        accounts: accts,
        reports: reports(bal('c1', '1000')),
        post: () => { throw new ApiError(400, 'invalid', '餘額不足', 'balances[0].delta') },
      })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('2500')
      await deduct(w).setValue('c1')
      await submit(w)
      expect(deduct(w).element.parentElement!.textContent).toContain('餘額不足')
      expect(w.emitted('saved')).toBeUndefined()
    })

    it('送出中停用扣款帳戶選單', async () => {
      let release!: () => void
      const gate = new Promise<void>((r) => { release = r })
      route({ accounts: accts, post: async () => { await gate; return { created: true, event: {} } } })
      const { w } = await mountForm()
      await w.find('input[name="amount"]').setValue('100')
      void w.find('form').trigger('submit')
      await flushPromises()
      expect(deduct(w).attributes('disabled')).toBeDefined()
      release()
      await flushPromises()
    })

    it('換種類時清空扣款帳戶', async () => {
      route({ accounts: accts })
      const { w } = await mountForm()
      await deduct(w).setValue('c1')
      await tab(w, '收入').trigger('click')
      await tab(w, '支出').trigger('click')
      await w.find('input[name="amount"]').setValue('100')
      await submit(w)
      expect(Object.keys(finance())).toEqual(['expenses'])
    })

    it('送出結果不明後重開，還原扣款帳戶', async () => {
      route({ accounts: accts, post: () => { throw new ApiError(0, 'internal', '連線失敗') } })
      const first = await mountForm()
      await first.w.find('input[name="amount"]').setValue('300')
      await deduct(first.w).setValue('c1')
      await submit(first.w)
      expect(first.manual.restore.value).toMatchObject({ deductAccountId: 'c1' })

      const w = mount(ManualFinanceForm, { props: { initialKind: 'expense', manual: first.manual } })
      await flushPromises()
      expect((deduct(w).element as HTMLSelectElement).value).toBe('c1')
    })
  })

  describe('轉移', () => {
    const cash2 = { id: 'c4', name: '薪轉', currency: 'TWD', status: 'active', type: 'cash' }
    const cashUsd2 = { id: 'c5', name: '美元定存', currency: 'USD', status: 'active', type: 'cash' }
    const sel = (w: ReturnType<typeof mount>, name: string) => w.find(`select[name="${name}"]`)
    const opts = (w: ReturnType<typeof mount>, name: string) => sel(w, name).findAll('option').map((o) => o.text())
    const fieldText = (w: ReturnType<typeof mount>, selector: string) => w.find(selector).element.closest('.field')!.textContent
    async function openTransfer(s: Setup) {
      route(s)
      const r = await mountForm()
      await tab(r.w, '轉移').trigger('click')
      await flushPromises()
      return r
    }

    it('種類分頁「轉移」排在「預算」之後', async () => {
      route({ accounts: [cash, cash2] })
      const { w } = await mountForm()
      expect(w.findAll('.tab').map((t) => t.text())).toEqual(['支出', '收入', '投資', '預算', '轉移'])
    })

    it('送出一筆轉移加轉出、轉入兩筆扣款', async () => {
      const { w } = await openTransfer({ accounts: [cash, cash2, bank, cashClosed] })
      expect(opts(w, 'from_account_id')).toEqual(['中信活存', '薪轉'])
      expect(w.find('input[name="fx_rate"]').exists()).toBe(false)
      expect(w.find('input[name="amount_to"]').exists()).toBe(false)
      await sel(w, 'from_account_id').setValue('c1')
      await sel(w, 'to_account_id').setValue('c4')
      await w.find('input[name="amount_from"]').setValue('10000')
      await submit(w)
      expect(finance().transfers).toEqual([
        expect.objectContaining({ from_account_id: 'c1', to_account_id: 'c4', amount_from: '10000', amount_to: '10000', fx_rate: null }),
      ])
      expect(finance().balances).toEqual([
        { account_id: 'c1', delta: '-10000' },
        { account_id: 'c4', delta: '10000' },
      ])
    })

    it('轉入選單只列同幣別且不是轉出帳戶的現金帳戶', async () => {
      const { w } = await openTransfer({ accounts: [cash, cash2, cashUsd, cashUsd2] })
      await sel(w, 'from_account_id').setValue('c1')
      expect(opts(w, 'to_account_id')).toEqual(['薪轉'])
    })

    it('改選不同幣別的轉出帳戶時轉入帳戶跟著換', async () => {
      const { w } = await openTransfer({ accounts: [cash, cash2, cashUsd, cashUsd2] })
      await sel(w, 'from_account_id').setValue('c1')
      await sel(w, 'to_account_id').setValue('c4')
      await sel(w, 'from_account_id').setValue('c2')
      expect((sel(w, 'to_account_id').element as HTMLSelectElement).value).toBe('c5')
      await w.find('input[name="amount_from"]').setValue('5')
      await submit(w)
      expect(finance().transfers).toEqual([expect.objectContaining({ from_account_id: 'c2', to_account_id: 'c5' })])
    })

    it('沒有兩個同幣別的現金帳戶時顯示空狀態', async () => {
      const { w } = await openTransfer({ accounts: [cash, cashUsd, bank] })
      expect(w.text()).toContain('沒有可轉移的帳戶')
      expect(w.find('form').exists()).toBe(false)
    })

    it('餘額不足的錯誤顯示在轉出帳戶', async () => {
      const { w } = await openTransfer({
        accounts: [cash, cash2],
        post: () => { throw new ApiError(400, 'invalid', '中信活存 扣款後餘額為 -100 TWD（原本 0 TWD），不可為負數', 'balances[0].delta') },
      })
      await w.find('input[name="amount_from"]').setValue('100')
      await submit(w)
      expect(fieldText(w, 'select[name="from_account_id"]')).toContain('不可為負數')
    })

    it('轉入帳戶的錯誤顯示在轉入帳戶，轉移欄位錯誤對到同名欄位', async () => {
      let field = 'balances[1].account_id'
      const { w } = await openTransfer({
        accounts: [cash, cash2],
        post: () => { throw new ApiError(400, 'invalid', '帳戶已關閉', field) },
      })
      await w.find('input[name="amount_from"]').setValue('100')
      await submit(w)
      expect(fieldText(w, 'select[name="to_account_id"]')).toContain('帳戶已關閉')
      field = 'transfers[0].note'
      await submit(w)
      expect(fieldText(w, 'input[name="note"]')).toContain('帳戶已關閉')
    })

    it('唯一幣別的現金帳戶不出現在轉出選單', async () => {
      const { w } = await openTransfer({ accounts: [cash, cash2, cashUsd] })
      expect(opts(w, 'from_account_id')).toEqual(['中信活存', '薪轉'])
    })

    it('送出結果不明後重開，還原轉移內容', async () => {
      const first = await openTransfer({ accounts: [cash, cash2], post: () => { throw new ApiError(0, 'internal', '連線失敗') } })
      await sel(first.w, 'from_account_id').setValue('c4')
      await sel(first.w, 'to_account_id').setValue('c1')
      await first.w.find('input[name="amount_from"]').setValue('300')
      await first.w.find('input[name="note"]').setValue('信用卡款')
      await submit(first.w)
      expect(first.manual.restore.value).toMatchObject({ kind: 'transfer' })

      const w = mount(ManualFinanceForm, { props: { initialKind: 'expense', manual: first.manual } })
      await flushPromises()
      expect(tab(w, '轉移').attributes('aria-pressed')).toBe('true')
      expect((sel(w, 'from_account_id').element as HTMLSelectElement).value).toBe('c4')
      expect((sel(w, 'to_account_id').element as HTMLSelectElement).value).toBe('c1')
      expect((w.find('input[name="amount_from"]').element as HTMLInputElement).value).toBe('300')
      expect((w.find('input[name="note"]').element as HTMLInputElement).value).toBe('信用卡款')
    })

    it('送出中種類分頁與帳戶選單停用', async () => {
      let release!: () => void
      const { w } = await openTransfer({
        accounts: [cash, cash2],
        post: () => new Promise((r) => { release = () => r({ created: true, event: {} }) }),
      })
      await w.find('input[name="amount_from"]').setValue('100')
      await w.find('form').trigger('submit')
      await flushPromises()
      expect(tab(w, '轉移').attributes('disabled')).toBeDefined()
      expect(sel(w, 'from_account_id').attributes('disabled')).toBeDefined()
      expect(sel(w, 'to_account_id').attributes('disabled')).toBeDefined()
      release()
      await flushPromises()
    })
  })
})
