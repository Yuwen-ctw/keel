import { computed } from 'vue'
import { useCatalog } from './catalog'
import type { Finance, LineRef } from './financeLines'

// 財務明細的顯示文字，帳戶名稱取自目錄
export function useFinanceDisplay() {
  const catalog = useCatalog()
  const accounts = computed(() => catalog.accounts.data.value ?? [])

  function accountName(id: string): string {
    return accounts.value.find((a) => a.id === id)?.name ?? '帳戶'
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

  return { lineDescription }
}
