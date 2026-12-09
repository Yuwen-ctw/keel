import { describe, expect, it } from 'vitest'
import {
  accountCurrencyOf,
  balanceCanDelta,
  balanceDeltaMode,
  tradeNeedsNew,
  transferCrossCurrency,
  canSaveAsTemplate,
  defaultTemplateName,
  editableLines,
  hasFixedLines,
  knownInstrument,
  nextPeriod,
  type Finance,
} from './financeLines'

const exp = { amount: '1', merchant: '', item: '', note: '', category_id: 'c', tag_ids: [] }

describe('editableLines', () => {
  it('editableLines 包含餘額且順序在轉移與投資交易之間', () => {
    const f = { expenses: [exp, exp], transfers: [{}], trades: [{}], balances: [{}] } as unknown as Finance
    expect(editableLines(f)).toEqual([
      { kind: 'expenses', index: 0 },
      { kind: 'expenses', index: 1 },
      { kind: 'transfers', index: 0 },
      { kind: 'balances', index: 0 },
      { kind: 'trades', index: 0 },
    ])
  })
})

describe('hasFixedLines', () => {
  it('有 balances 或 amendments 才為真', () => {
    expect(hasFixedLines({ balances: [{ account_id: 'a', amount: '1' }] })).toBe(true)
    expect(hasFixedLines({ amendments: [{}] })).toBe(true)
    expect(hasFixedLines({ expenses: [exp] })).toBe(false)
  })
})

describe('canSaveAsTemplate', () => {
  const ev = (over: Record<string, unknown> = {}, finance: unknown = { expenses: [exp] }) => ({
    kind: 'general',
    status: 'draft',
    payload: { finance },
    ...over,
  })
  it('一般草稿只有支出可存', () => expect(canSaveAsTemplate(ev())).toBe(true))
  it('薪資草稿可存', () => expect(canSaveAsTemplate(ev({ kind: 'salary' }))).toBe(true))
  it('已確認不可存', () => expect(canSaveAsTemplate(ev({ status: 'confirmed' }))).toBe(false))
  it('餐點不可存', () => expect(canSaveAsTemplate(ev({ kind: 'meal' }))).toBe(false))
  it('含 balances 不可存', () =>
    expect(canSaveAsTemplate(ev({}, { expenses: [exp], balances: [{}] }))).toBe(false))
  it('含 amendments 不可存', () =>
    expect(canSaveAsTemplate(ev({}, { expenses: [exp], amendments: [{}] }))).toBe(false))
  it('沒有任何明細不可存', () => expect(canSaveAsTemplate(ev({}, {}))).toBe(false))
  it('payload 有 finance 以外的鍵不可存', () =>
    expect(
      canSaveAsTemplate({
        kind: 'general',
        status: 'draft',
        payload: { finance: { expenses: [exp] }, diet: {} },
      }),
    ).toBe(false))
  it('沒有 payload 不可存', () =>
    expect(canSaveAsTemplate({ kind: 'general', status: 'draft' })).toBe(false))
})

describe('nextPeriod', () => {
  it('每月', () => expect(nextPeriod(5, 1, '2026-11-05')).toBe('2026-12-05'))
  it('月底截斷', () => expect(nextPeriod(31, 1, '2026-01-31')).toBe('2026-02-28'))
  it('每三個月跨年', () => expect(nextPeriod(31, 3, '2026-11-30')).toBe('2027-02-28'))
  it('閏年回到 29 日', () => expect(nextPeriod(29, 12, '2027-02-28')).toBe('2028-02-29'))
})

describe('defaultTemplateName', () => {
  const f = { expenses: [exp] }
  const labels = () => '房租'
  it('備註非空用備註', () => expect(defaultTemplateName('月費', f, labels)).toBe('月費'))
  it('備註空用第一筆標籤', () => expect(defaultTemplateName('  ', f, labels)).toBe('房租'))
  it('超過 50 字截成 50 字', () => {
    const long = '字'.repeat(60)
    expect(Array.from(defaultTemplateName(long, f, labels))).toHaveLength(50)
  })
  it('以字元計數不切壞代理對', () => {
    const long = '😀'.repeat(60)
    expect(Array.from(defaultTemplateName(long, f, labels))).toHaveLength(50)
  })
})

describe('扣款範本', () => {
  const mk = (balances: unknown[]) => ({
    kind: 'general',
    status: 'draft',
    payload: { finance: { expenses: [exp], balances } },
  })
  it('支出加扣款快照可以存成範本，一般快照不行', () => {
    expect(canSaveAsTemplate(mk([{ account_id: 'a', amount: '0', delta: '-100' }]))).toBe(true)
    expect(canSaveAsTemplate(mk([{ account_id: 'a', amount: '5' }]))).toBe(false)
    expect(canSaveAsTemplate(mk([{ account_id: 'a', amount: '0', delta: '-1' }, { account_id: 'b', amount: '5' }]))).toBe(false)
  })
})

describe('欄位區與定義共用的判斷', () => {
  const cur = (id: string): 'TWD' | 'USD' => (id === 'u' ? 'USD' : 'TWD')
  it('transferCrossCurrency', () => {
    expect(transferCrossCurrency({ from_account_id: 't', to_account_id: 'u' }, cur)).toBe(true)
    expect(transferCrossCurrency({ from_account_id: 't', to_account_id: 't2' }, cur)).toBe(false)
    expect(transferCrossCurrency({ from_account_id: 't', to_account_id: '' }, cur)).toBe(false)
  })
  it('balanceCanDelta 與 balanceDeltaMode', () => {
    expect(balanceCanDelta('cash', false)).toBe(true)
    expect(balanceCanDelta('cash', true)).toBe(false)
    expect(balanceCanDelta('bank', false)).toBe(false)
    expect(balanceDeltaMode({ delta: '' })).toBe(true)
    expect(balanceDeltaMode({ delta: null })).toBe(false)
    expect(balanceDeltaMode({})).toBe(false)
    expect(balanceDeltaMode({ delta: '5' }, false)).toBe(false)
  })
  it('tradeNeedsNew', () => {
    const x = { account_id: 'a', symbol: ' 2330 ' }
    expect(tradeNeedsNew(x, () => false)).toBe(true)
    expect(tradeNeedsNew(x, () => true)).toBe(false)
    expect(tradeNeedsNew(x)).toBe(false)
    expect(tradeNeedsNew({ account_id: 'a', symbol: '  ' }, () => false)).toBe(false)
    expect(tradeNeedsNew({ account_id: 'a' }, () => false)).toBe(false)
  })
  it('accountCurrencyOf', () => {
    const f = accountCurrencyOf([{ id: 'u', currency: 'USD' }, { id: 't', currency: 'TWD' }])
    expect([f('u'), f('t'), f('x')]).toEqual(['USD', 'TWD', 'TWD'])
  })
})

describe('knownInstrument', () => {
  const accounts = [
    { id: 'tw', currency: 'TWD' },
    { id: 'us', currency: 'USD' },
  ]
  const instruments = [
    { symbol: '0050', market: 'TW' },
    { symbol: 'VT', market: 'US' },
  ]
  it('台幣帳戶找 TW、美元帳戶找 US，代號不分大小寫並去空白', () => {
    const known = knownInstrument(accounts, instruments)
    expect(known('tw', '0050')).toBe(true)
    expect(known('us', ' vt ')).toBe(true)
    expect(known('tw', 'VT')).toBe(false)
    expect(known('us', '0050')).toBe(false)
  })
  it('找不到帳戶視為台幣；標的清單未載入時都不認得', () => {
    expect(knownInstrument(accounts, instruments)('x', '0050')).toBe(true)
    expect(knownInstrument(accounts, null)('tw', '0050')).toBe(false)
  })
})
