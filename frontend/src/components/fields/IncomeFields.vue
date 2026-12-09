<script setup lang="ts">
import { computed, watch } from 'vue'
import { catalogList, categoryLabel, useCatalog, type Account, type Category } from '../../lib/catalog'
import { isLocked, withAccountCurrency, type IncomeLine } from '../../lib/financeLines'
import { catalogCtx } from '../../lib/items/ctx'
import { incomeDef } from '../../lib/items/finance'
import ItemField from '../ItemField.vue'
import { useFieldModel, useOriginal } from './useFieldModel'

// 受控欄位區：目錄預設取自 useCatalog；外框表單可傳入同名 props 覆寫
const props = defineProps<{
  modelValue: IncomeLine
  errors?: Record<string, string>
  locked?: string[]
  disabled?: boolean
  original?: Partial<IncomeLine>
  categories?: Category[]
  accounts?: Account[]
  // 修改提案：不依帳戶修正幣別（幣別維持目標紀錄的值，開啟時不送出變更）
  keepCurrency?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [IncomeLine] }>()

// 目錄來源只在 setup 決定一次：這幾個目錄 props 不可在 undefined 與有值之間切換
const catalog = props.categories && props.accounts ? null : useCatalog()
const categories = computed(() => props.categories ?? catalog?.income.data.value ?? [])
const accounts = computed(() => props.accounts ?? catalog?.accounts.data.value ?? [])

const { set, bind } = useFieldModel(props, (x) => emit('update:modelValue', x))
const amount = bind('amount')
const note = bind('note')
const categoryId = bind('category_id')
const currencyModel = bind('currency', (c) => c ?? 'TWD')

const lk = (name: string) => isLocked(props.locked, name) || !!props.disabled
const err = (name: string) => props.errors?.[name]

// 原值比對：名稱依目錄狀態顯示（外框傳入的清單視為已載入）
const ctx = computed(() =>
  catalogCtx({
    incomeCats: props.categories ?? (catalog ? catalogList(catalog.income) : null),
    accounts: props.accounts ?? (catalog ? catalogList(catalog.accounts) : null),
  }),
)
const { mark, restore, patchOf } = useOriginal({
  value: () => props.modelValue,
  original: () => props.original,
  set,
  def: () => incomeDef,
  ctx: () => ctx.value,
})

const categoryOptions = computed(() => categories.value.filter((c) => c.status !== 'archived' || c.id === categoryId.value))
const accountOptions = computed(() => accounts.value.filter((a) => a.status !== 'closed' || a.id === accountModel.value))
const selectedAccount = computed(() => accounts.value.find((a) => a.id === accountModel.value))

// 選了帳戶就以帳戶幣別為準，同時更新幣別
const accountModel = computed({
  get: () => props.modelValue.account_id ?? '',
  set: (id: string) => {
    const acct = accounts.value.find((a) => a.id === id)
    set({ account_id: id === '' ? null : id, ...(acct ? { currency: acct.currency as IncomeLine['currency'] } : {}) })
  },
})
// 帳戶的幣別與明細不同時（開啟時或帳戶清單晚到）以帳戶為準；幣別鎖定或修改提案時不改
watch(
  () => selectedAccount.value?.currency,
  () => {
    if (props.keepCurrency || isLocked(props.locked, 'currency')) return
    const next = withAccountCurrency(props.modelValue, accounts.value)
    if (next !== props.modelValue) set({ currency: next.currency })
  },
  { immediate: true },
)
// 顯示在欄位下的錯誤鍵（依目前顯示的欄位）：其餘錯誤由彈窗顯示在表單上方
defineExpose({ errorKeys: computed(() => ['amount', 'category_id', 'account_id', 'currency', 'note']) })
</script>

<template>
  <div class="form">
    <ItemField class="field" label="金額" :error="err('amount')" :original="mark('amount')" :disabled="lk('amount')" @restore="restore('amount')">
      <input v-model="amount" type="text" inputmode="decimal" name="amount" :disabled="lk('amount')" :aria-invalid="!!err('amount')" />
    </ItemField>
    <ItemField class="field" label="分類" :error="err('category_id')" :original="mark('category_id')" :disabled="lk('category_id')" @restore="restore('category_id')">
      <select v-model="categoryId" name="category_id" :disabled="lk('category_id')" :aria-invalid="!!err('category_id')">
        <option v-for="c in categoryOptions" :key="c.id" :value="c.id">{{ categoryLabel(categories, c.id) }}</option>
      </select>
    </ItemField>
    <ItemField class="field" label="入帳帳戶" :error="err('account_id')" :original="mark('account_id')" :disabled="lk('account_id')" @restore="restore('account_id')">
      <select v-model="accountModel" name="account_id" :disabled="lk('account_id')" :aria-invalid="!!err('account_id')">
        <option value="">不指定</option>
        <option v-for="a in accountOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
    </ItemField>
    <!-- 幣別沒有自己的欄位文字：以金額的文字比對（原本的金額依原幣別顯示） -->
    <ItemField
      class="field"
      label="幣別"
      :error="err('currency')"
      :original="mark('amount', patchOf('currency'))"
      :disabled="lk('currency') || !!selectedAccount"
      @restore="restore('amount', patchOf('currency'))"
    >
      <select v-if="!selectedAccount" v-model="currencyModel" name="currency" :disabled="lk('currency')" :aria-invalid="!!err('currency')">
        <option value="TWD">TWD</option>
        <option value="USD">USD</option>
      </select>
      <input v-else type="text" name="currency" :disabled="lk('currency')" :value="selectedAccount.currency" readonly />
    </ItemField>
    <ItemField class="field" label="備註" :error="err('note')" :original="mark('note')" :disabled="lk('note')" @restore="restore('note')">
      <input v-model="note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
    </ItemField>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
