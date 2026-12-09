import { shallowRef } from 'vue'
import { api } from './api'
import { knownInstrument } from './financeLines'

// 投資標的清單的共用快取：卡片與修改彈窗共用，同時只發一個請求。
// 值：清單 = 已讀到；null = 尚未讀到（讀取中或失敗）。失敗不記住，下次呼叫 loadInstruments 時重讀
export interface Instrument {
  symbol: string
  market: string
}

const list = shallowRef<Instrument[] | null>(null)
let pending: Promise<void> | null = null
// 世代：清除時遞增；請求完成時世代已不同（期間被清除）就不寫回，也不動新世代的請求
let generation = 0

export function instrumentList(): Instrument[] | null {
  return list.value
}

export function loadInstruments(): Promise<void> {
  if (list.value) return Promise.resolve()
  if (pending) return pending
  const gen = generation
  const req = api<{ items: Instrument[] }>('GET', '/v1/instruments')
    .then((r) => {
      if (gen === generation) list.value = r.items
    })
    .catch(() => undefined)
    .finally(() => {
      if (pending === req) pending = null
    })
  pending = req
  return req
}

// 確認了含投資交易的草稿後可能新增了標的：清除，之後重新讀取
export function forgetInstruments(): void {
  generation++
  pending = null
  list.value = null
}

// 代號在該帳戶市場是否已有標的。清單還不知道（讀取中或失敗）時一律視為已知：
// 不因清單未讀到就要求填新標的的名稱與類別，由後端判斷
export function isKnownInstrumentFor(
  accounts: { id: string; currency: string }[],
): (accountId: string, symbol: string) => boolean {
  const items = list.value
  return items ? knownInstrument(accounts, items) : () => true
}
