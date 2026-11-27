import { computed } from 'vue'
import { useCatalog } from './catalog'
import { formatMoney, formatPrice } from './money'
import type { Finance, LineKind, LineRef, TradeLine } from './financeLines'

export const LINE_KIND_LABEL: Record<LineKind, string> = {
  expenses: '支出',
  incomes: '收入',
  budget_entries: '預算異動',
  transfers: '轉移',
  trades: '投資交易',
}

// 投資交易的標的：代號 名稱（新標的・股票）；沒有代號時省略，沒有名稱時只顯示代號
export function tradeSymbol(x: Pick<TradeLine, 'symbol' | 'name' | 'asset_class' | 'new_instrument'>): string {
  if (!x.symbol) return ''
  return `${x.symbol}${x.name ? ` ${x.name}` : ''}（${x.new_instrument ? '新標的・' : ''}${x.asset_class === 'bond' ? '債券' : '股票'}）`
}

// 財務明細的顯示文字，帳戶名稱與幣別取自目錄
export function useFinanceDisplay() {
  const catalog = useCatalog()
  const accounts = computed(() => catalog.accounts.data.value ?? [])

  function accountName(id: string): string {
    return accounts.value.find((a) => a.id === id)?.name ?? '帳戶'
  }
  // 帳戶幣別（TWD／USD）；找不到帳戶時以 TWD 顯示
  function accountCurrency(id: string): 'TWD' | 'USD' {
    return accounts.value.find((a) => a.id === id)?.currency === 'USD' ? 'USD' : 'TWD'
  }
  function acctMoney(amount: string, accountId: string): string {
    return formatMoney(amount, { currency: accountCurrency(accountId) })
  }
  function acctPrice(price: string, accountId: string): string {
    return formatPrice(price, { currency: accountCurrency(accountId) })
  }

  // 選單標籤：類型、描述、金額
  function lineLabel(f: Finance, ref: LineRef): string {
    const type = LINE_KIND_LABEL[ref.kind]
    let desc = ''
    let amount = ''
    if (ref.kind === 'expenses') {
      const x = f.expenses![ref.index]
      desc = [x.merchant, x.item].filter(Boolean).join(' · ')
      amount = formatMoney(x.amount, { currency: x.currency })
    } else if (ref.kind === 'incomes') {
      const x = f.incomes![ref.index]
      desc = x.note ?? ''
      amount = formatMoney(x.amount, { currency: x.currency })
    } else if (ref.kind === 'budget_entries') {
      const x = f.budget_entries![ref.index]
      desc = x.note ?? ''
      amount = formatMoney(x.amount, { currency: x.currency })
    } else if (ref.kind === 'transfers') {
      const x = f.transfers![ref.index]
      desc = `${accountName(x.from_account_id)} → ${accountName(x.to_account_id)}`
      amount = acctMoney(x.amount_from, x.from_account_id)
    } else {
      const x = f.trades![ref.index]
      desc = x.symbol ?? ''
      amount = `${x.quantity} × ${acctPrice(x.price, x.account_id)}`
    }
    return [type, desc, amount].filter(Boolean).join(' ')
  }

  return { accountName, accountCurrency, acctMoney, acctPrice, lineLabel }
}
