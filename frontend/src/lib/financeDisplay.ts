import { computed } from 'vue'
import { useCatalog } from './catalog'
import { formatMoney, formatPrice, isZeroMoney } from './money'
import type { Finance, LineKind, LineRef, TradeLine } from './financeLines'

export const LINE_KIND_LABEL: Record<LineKind, string> = {
  expenses: '支出',
  incomes: '收入',
  budget_entries: '預算異動',
  transfers: '轉移',
  balances: '餘額',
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
  // 預算異動的幣別：明細有 currency 就用，否則（範本 payload 為空字串）依預算分類的幣別
  function budgetCurrency(x: { budget_id: string; currency?: string }): 'TWD' | 'USD' {
    if (x.currency === 'USD' || x.currency === 'TWD') return x.currency
    return (catalog.budget.data.value ?? []).find((c) => c.id === x.budget_id)?.currency === 'USD' ? 'USD' : 'TWD'
  }
  function acctMoney(amount: string, accountId: string): string {
    return formatMoney(amount, { currency: accountCurrency(accountId) })
  }
  function acctPrice(price: string, accountId: string): string {
    return formatPrice(price, { currency: accountCurrency(accountId) })
  }

  // 明細描述：支出為店家 · 品項，其餘為備註、帳戶或代號
  function lineDescription(f: Finance, ref: LineRef): string {
    if (ref.kind === 'expenses') {
      const x = f.expenses![ref.index]
      return [x.merchant, x.item].filter(Boolean).join(' · ')
    }
    if (ref.kind === 'incomes') return f.incomes![ref.index].note ?? ''
    if (ref.kind === 'budget_entries') return f.budget_entries![ref.index].note ?? ''
    if (ref.kind === 'transfers') {
      const x = f.transfers![ref.index]
      return `${accountName(x.from_account_id)} → ${accountName(x.to_account_id)}`
    }
    if (ref.kind === 'balances') return accountName(f.balances![ref.index].account_id)
    return f.trades![ref.index].symbol ?? ''
  }

  // 選單標籤：類型、描述、金額
  function lineLabel(f: Finance, ref: LineRef): string {
    const type = LINE_KIND_LABEL[ref.kind]
    const desc = lineDescription(f, ref)
    let amount = ''
    if (ref.kind === 'expenses') {
      const x = f.expenses![ref.index]
      amount = formatMoney(x.amount, { currency: x.currency })
    } else if (ref.kind === 'incomes') {
      const x = f.incomes![ref.index]
      amount = formatMoney(x.amount, { currency: x.currency })
    } else if (ref.kind === 'budget_entries') {
      const x = f.budget_entries![ref.index]
      amount = formatMoney(x.amount, { currency: budgetCurrency(x) })
    } else if (ref.kind === 'transfers') {
      const x = f.transfers![ref.index]
      amount = acctMoney(x.amount_from, x.from_account_id)
    } else if (ref.kind === 'balances') {
      const x = f.balances![ref.index]
      amount =
        x.delta != null
          ? (x.delta.startsWith('-') || isZeroMoney(x.delta) ? '' : '+') + acctMoney(x.delta, x.account_id)
          : acctMoney(x.amount, x.account_id)
    } else {
      const x = f.trades![ref.index]
      amount = `${x.quantity} × ${acctPrice(x.price, x.account_id)}`
    }
    return [type, desc, amount].filter(Boolean).join(' ')
  }

  return { accountName, accountCurrency, budgetCurrency, acctMoney, acctPrice, lineDescription, lineLabel }
}
