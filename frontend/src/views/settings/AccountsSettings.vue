<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../../lib/api'
import { reloadCatalog } from '../../lib/catalog'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import Button from '../../components/Button.vue'
import FormField from '../../components/FormField.vue'
import Sheet from '../../components/Sheet.vue'

interface Account {
  id: string
  name: string
  institution: string
  type: string
  currency: string
  status: string
  basket_mode?: string
}

const TYPES: Record<string, string> = {
  cash: '現金',
  brokerage: '證券',
  valued_asset: '估值資產',
  loan: '貸款',
  credit_card: '信用卡',
}
const BASKETS: Record<string, string> = { holdings: '只算持股', account: '含帳戶現金' }

const list = useResource(async () => (await api<{ items: Account[] }>('GET', '/v1/accounts')).items)
const items = computed(() => list.data.value ?? [])

async function refresh() {
  await list.reload()
  reloadCatalog()
}

// 新增
const showAdd = ref(false)
const add = reactive({ name: '', institution: '', type: 'cash', currency: 'TWD', basket: '' })
const addForm = useFormErrors(['name', 'institution', 'type', 'currency', 'basket_mode'])
function openAdd() {
  Object.assign(add, { name: '', institution: '', type: 'cash', currency: 'TWD', basket: '' })
  addForm.clear()
  showAdd.value = true
}
async function submitAdd() {
  addForm.clear()
  if (add.type === 'brokerage' && !add.basket) {
    addForm.errors.basket_mode = '請選擇籃子邊界'
    return
  }
  const body: Record<string, string> = {
    name: add.name,
    institution: add.institution,
    type: add.type,
    currency: add.currency,
  }
  if (add.type === 'brokerage') body.basket_mode = add.basket
  const ok = await addForm.run(() => api('POST', '/v1/accounts', body))
  if (ok) {
    showAdd.value = false
    await refresh()
  }
}

// 修改
const editing = ref<Account | null>(null)
const showEdit = ref(false)
const edit = reactive({ name: '', institution: '' })
const editForm = useFormErrors(['name', 'institution', 'status'])
function openEdit(a: Account) {
  editing.value = a
  edit.name = a.name
  edit.institution = a.institution
  editForm.clear()
  showEdit.value = true
}
watch(showEdit, (v) => {
  if (!v) editing.value = null
})
async function patch(body: Record<string, string>) {
  const a = editing.value
  if (!a) return
  const ok = await editForm.run(() => api('PATCH', `/v1/accounts/${a.id}`, body))
  if (ok) {
    showEdit.value = false
    await refresh()
  }
}
function submitEdit() {
  const a = editing.value
  if (!a) return
  const body: Record<string, string> = {}
  if (edit.name !== a.name) body.name = edit.name
  if (edit.institution !== a.institution) body.institution = edit.institution
  if (Object.keys(body).length === 0) {
    showEdit.value = false
    return
  }
  void patch(body)
}
</script>

<template>
  <div class="st-page">
    <div class="st-bar">
      <p class="st-muted">管理現金、證券、貸款與信用卡等帳戶。</p>
      <Button data-testid="add-account" @click="openAdd">新增帳戶</Button>
    </div>

    <p v-if="list.error.value" class="st-err" role="alert">
      {{ list.error.value.message }}
      <button type="button" class="st-link" @click="list.reload()">重試</button>
    </p>
    <p v-else-if="!list.data.value" class="st-muted">載入中…</p>
    <p v-else-if="items.length === 0" class="st-muted">還沒有帳戶</p>
    <ul v-else class="st-list">
      <li v-for="a in items" :key="a.id" class="st-row" data-testid="account-row">
        <div class="st-main">
          <span class="name">{{ a.name }}</span>
          <span class="st-sub">
            {{ TYPES[a.type] ?? a.type }}　{{ a.currency }}<template v-if="a.basket_mode">　{{ BASKETS[a.basket_mode] }}</template>
          </span>
        </div>
        <span class="st-badge" :class="{ off: a.status !== 'active' }">{{ a.status === 'active' ? '使用中' : '已關閉' }}</span>
        <button type="button" class="st-link" data-testid="edit-account" :aria-label="`編輯 ${a.name}`" @click="openEdit(a)">編輯</button>
      </li>
    </ul>

    <Sheet v-model="showAdd" title="新增帳戶">
      <form class="st-form" novalidate @submit.prevent="submitAdd">
        <p v-if="addForm.general.value" class="st-err" role="alert">{{ addForm.general.value }}</p>
        <FormField label="名稱" :error="addForm.errors.name"><input v-model="add.name" type="text" maxlength="50" /></FormField>
        <FormField label="機構" :error="addForm.errors.institution"><input v-model="add.institution" type="text" /></FormField>
        <FormField label="類型" :error="addForm.errors.type">
          <select v-model="add.type">
            <option v-for="(label, k) in TYPES" :key="k" :value="k">{{ label }}</option>
          </select>
        </FormField>
        <FormField label="幣別" :error="addForm.errors.currency">
          <select v-model="add.currency">
            <option value="TWD">TWD 新台幣</option>
            <option value="USD">USD 美元</option>
          </select>
        </FormField>
        <FormField v-if="add.type === 'brokerage'" label="籃子邊界" :error="addForm.errors.basket_mode">
          <select v-model="add.basket">
            <option value="">請選擇</option>
            <option value="holdings">只算持股</option>
            <option value="account">含帳戶現金</option>
          </select>
        </FormField>
        <Button type="submit" variant="primary" block :disabled="addForm.busy.value">建立</Button>
      </form>
    </Sheet>

    <Sheet v-model="showEdit" title="修改帳戶">
      <form class="st-form" novalidate @submit.prevent="submitEdit">
        <p v-if="editForm.general.value" class="st-err" role="alert">{{ editForm.general.value }}</p>
        <FormField label="名稱" :error="editForm.errors.name"><input v-model="edit.name" type="text" maxlength="50" /></FormField>
        <FormField label="機構" :error="editForm.errors.institution"><input v-model="edit.institution" type="text" /></FormField>
        <p class="st-muted">類型、幣別與籃子邊界建立後不能修改。</p>
        <Button type="submit" variant="primary" block :disabled="editForm.busy.value">儲存</Button>
        <Button
          v-if="editing && editing.status === 'active'"
          variant="danger"
          block
          :disabled="editForm.busy.value"
          @click="patch({ status: 'closed' })"
        >關閉帳戶</Button>
        <Button
          v-else-if="editing"
          variant="secondary"
          block
          :disabled="editForm.busy.value"
          @click="patch({ status: 'active' })"
        >重新啟用</Button>
      </form>
    </Sheet>
  </div>
</template>
