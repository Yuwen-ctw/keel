<script setup lang="ts">
import { computed } from 'vue'
import { categoryLabel, useCatalog, type Account, type Category } from '../../lib/catalog'
import { isLocked, type IncomeLine } from '../../lib/financeLines'
import { useFieldModel } from './useFieldModel'

// 受控欄位區：目錄預設取自 useCatalog；外框表單可傳入同名 props 覆寫
const props = defineProps<{
  modelValue: IncomeLine
  errors?: Record<string, string>
  locked?: string[]
  disabled?: boolean
  original?: Partial<IncomeLine>
  categories?: Category[]
  accounts?: Account[]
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
</script>

<template>
  <div class="form">
    <label class="field">
      <span class="lbl">金額</span>
      <input v-model="amount" type="text" inputmode="decimal" name="amount" :disabled="lk('amount')" :aria-invalid="!!err('amount')" />
      <span v-if="err('amount')" class="err" role="alert">{{ err('amount') }}</span>
    </label>
    <label class="field">
      <span class="lbl">分類</span>
      <select v-model="categoryId" name="category_id" :disabled="lk('category_id')" :aria-invalid="!!err('category_id')">
        <option v-for="c in categoryOptions" :key="c.id" :value="c.id">{{ categoryLabel(categories, c.id) }}</option>
      </select>
      <span v-if="err('category_id')" class="err" role="alert">{{ err('category_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">入帳帳戶</span>
      <select v-model="accountModel" name="account_id" :disabled="lk('account_id')" :aria-invalid="!!err('account_id')">
        <option value="">不指定</option>
        <option v-for="a in accountOptions" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
      <span v-if="err('account_id')" class="err" role="alert">{{ err('account_id') }}</span>
    </label>
    <label class="field">
      <span class="lbl">幣別</span>
      <select v-if="!selectedAccount" v-model="currencyModel" name="currency" :disabled="lk('currency')" :aria-invalid="!!err('currency')">
        <option value="TWD">TWD</option>
        <option value="USD">USD</option>
      </select>
      <input v-else type="text" name="currency" :disabled="lk('currency')" :value="selectedAccount.currency" readonly />
      <span v-if="err('currency')" class="err" role="alert">{{ err('currency') }}</span>
    </label>
    <label class="field">
      <span class="lbl">備註</span>
      <input v-model="note" type="text" name="note" :disabled="lk('note')" :aria-invalid="!!err('note')" />
      <span v-if="err('note')" class="err" role="alert">{{ err('note') }}</span>
    </label>
  </div>
</template>

<style scoped src="../lineForm.css"></style>
