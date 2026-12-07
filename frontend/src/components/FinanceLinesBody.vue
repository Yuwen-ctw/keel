<script setup lang="ts">
import { computed } from 'vue'
import { catalogList, categoryLabel, tagName as tagLabel, useCatalog } from '../lib/catalog'
import { formatMoney } from '../lib/money'
import { tradeSymbol, useFinanceDisplay } from '../lib/financeDisplay'
import { balanceText, type Finance } from '../lib/financeLines'

const props = defineProps<{ finance: Finance; deltaOnly?: boolean }>()

const catalog = useCatalog()
const expenseCats = computed(() => catalogList(catalog.expense))
const budgetCats = computed(() => catalogList(catalog.budget))
const tagCats = computed(() => catalogList(catalog.tag))
const { accountName, acctMoney, acctPrice, budgetCurrency } = useFinanceDisplay()

// 分類、標籤、預算名稱；目錄載入中為空字串、不顯示該標籤，載入失敗為「—」
const expenses = computed(() =>
  (props.finance.expenses ?? []).map((x) => ({
    ...x,
    category: categoryLabel(expenseCats.value, x.category_id),
    tags: x.tag_ids.map((t) => tagLabel(tagCats.value, t)).filter(Boolean),
    budget: x.budget_override_id ? categoryLabel(budgetCats.value, String(x.budget_override_id)) : '',
  })),
)

interface OtherLine {
  text: string
  neg?: boolean
}

const otherLines = computed<OtherLine[]>(() => {
  const f = props.finance
  const out: OtherLine[] = []
  for (const x of f.incomes ?? []) out.push({ text: `收入 ${formatMoney(x.amount, { currency: x.currency })}${x.note ? ' · ' + x.note : ''}` })
  for (const x of f.budget_entries ?? []) out.push({ text: `預算異動 ${formatMoney(x.amount, { currency: budgetCurrency(x) })}${x.note ? ' · ' + x.note : ''}` })
  for (const x of f.transfers ?? [])
    out.push({ text: `轉移 ${accountName(x.from_account_id)} → ${accountName(x.to_account_id)} ${acctMoney(x.amount_from, x.from_account_id)}` })
  for (const x of f.balances ?? []) {
    const b = balanceText(x, (m) => acctMoney(m, x.account_id), { deltaOnly: props.deltaOnly })
    out.push({ text: `${b.label} ${accountName(x.account_id)} ${b.text}`, neg: b.negative })
  }
  for (const x of f.trades ?? [])
    out.push({
      text: `投資交易 ${tradeSymbol(x)}${x.quantity} × ${acctPrice(x.price, x.account_id)}${x.fee ? ' · 手續費 ' + acctPrice(x.fee, x.account_id) : ''}${x.tax ? ' · 稅 ' + acctPrice(x.tax, x.account_id) : ''}${x.note ? ' · ' + x.note : ''}`,
    })
  return out
})
</script>

<template>
  <div v-for="(x, i) in expenses" :key="i" class="expense">
    <div class="main">
      <span class="what">{{ [x.merchant, x.item].filter(Boolean).join(' · ') || '支出' }}</span>
      <span class="amount">{{ formatMoney(x.amount, { currency: x.currency }) }}</span>
    </div>
    <div class="chips">
      <span v-if="x.category" class="chip">{{ x.category }}</span>
      <span v-for="(t, ti) in x.tags" :key="ti" class="chip">{{ t }}</span>
      <span v-if="x.budget" class="chip">預算：{{ x.budget }}</span>
    </div>
    <p v-if="x.note" class="note">{{ x.note }}</p>
  </div>
  <p v-for="(line, i) in otherLines" :key="'o' + i" class="line" :class="{ neg: line.neg }">{{ line.text }}</p>
</template>

<style scoped>
.expense + .expense {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.main {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
}
.what {
  font-weight: 600;
  overflow-wrap: anywhere;
}
.amount {
  font-size: var(--fs-2xl);
  font-weight: 700;
  white-space: nowrap;
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 8px;
}
.chip {
  padding: 2px 10px;
  border-radius: var(--radius-tag);
  background: var(--bg-subtle);
  font-size: var(--fs-md);
  color: var(--text-muted);
}
.note,
.line {
  margin-top: 8px;
  font-size: var(--fs-body-sm);
  color: var(--text-muted);
  overflow-wrap: anywhere;
}
.line.neg {
  color: var(--danger);
}
</style>
