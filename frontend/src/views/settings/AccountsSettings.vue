<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import Sortable from 'sortablejs'
import { api } from '../../lib/api'
import { reloadCatalog } from '../../lib/catalog'
import { moveId } from '../../lib/reorder'
import Icon from '../../components/Icon.vue'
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

// 新增表單的類型選項；與 GROUP_TITLES 只有 cash 不同（表單用「現金」、分組標題用「現金存款」），修改時兩邊一起檢查
const TYPES: Record<string, string> = {
  cash: '現金',
  brokerage: '證券',
  valued_asset: '估值資產',
  loan: '貸款',
  credit_card: '信用卡',
}
// 設定頁分組標題；順序同後端回傳的類型順序。與 TYPES 只有 cash 不同（「現金存款」對「現金」），修改時兩邊一起檢查
const GROUP_TITLES: Record<string, string> = {
  cash: '現金存款',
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

// 依類型分組，沒有帳戶的類型不顯示
const groups = computed(() =>
  Object.keys(GROUP_TITLES)
    .map((type) => ({ type, title: GROUP_TITLES[type], rows: items.value.filter((a) => a.type === type) }))
    .filter((g) => g.rows.length > 0),
)

// 拖曳排序：每個類型一個清單、一個 Sortable，group 名稱各不相同所以只能組內移動
const listEls = new Map<string, HTMLElement>()
function setListEl(type: string, el: unknown) {
  if (el instanceof HTMLElement) listEls.set(type, el)
  else listEls.delete(type)
}
let sortables: Sortable[] = []
const saving = ref(false)
const orderError = ref('')
// 儲存中或列表載入中不能拖曳
const locked = computed(() => saving.value || list.loading.value)
watch(locked, (v) => {
  for (const s of sortables) s.option('disabled', v)
})
// 拖曳進行中資料被換掉時（例如新增帳戶後重新載入），延到放開後才重建，並放棄這次拖曳
let dragging = false
let stale = false
// 變更時 Vue 重新建立整個列表（拖曳中資料被換掉後用）
const renderKey = ref(0)

function rebuildSortables() {
  for (const s of sortables) s.destroy()
  sortables = []
  for (const [type, el] of listEls) {
    if (!el.isConnected) continue
    sortables.push(
      Sortable.create(el, {
        handle: '.drag-handle',
        group: `account-${type}`,
        animation: 150,
        disabled: locked.value,
        onStart: () => (dragging = true),
        onEnd: (e) => void onDrop(e, type),
      }),
    )
  }
}
watch(
  groups,
  () =>
    void nextTick(() => {
      if (dragging) stale = true
      else rebuildSortables()
    }),
  { flush: 'post' },
)
onMounted(rebuildSortables)
onBeforeUnmount(() => {
  for (const s of sortables) s.destroy()
  sortables = []
})

async function onDrop(e: Sortable.SortableEvent, type: string) {
  dragging = false
  // 拖曳中資料已被換掉：DOM 與新資料的對應無法還原，整個列表重新建立，這次拖曳不存檔
  if (stale) {
    stale = false
    renderKey.value++
    await nextTick()
    rebuildSortables()
    return
  }
  const { item, from, oldIndex, newIndex } = e
  if (oldIndex === undefined || newIndex === undefined || oldIndex === newIndex) return
  // 把 SortableJS 動過的 DOM 放回原位，畫面順序交給 Vue 依資料重新排列
  from.removeChild(item)
  from.insertBefore(item, from.children[oldIndex] ?? null)
  const group = groups.value.find((g) => g.type === type)
  if (!group) return
  const ids = moveId(group.rows.map((a) => a.id), oldIndex, newIndex)
  const byId = new Map(items.value.map((a) => [a.id, a]))
  list.data.value = items.value.flatMap((a, i, all) => {
    if (a.type !== type) return [a]
    // 該類型的帳戶在原位置連續排列，於第一個位置放入新順序
    return all.findIndex((x) => x.type === type) === i ? ids.map((id) => byId.get(id)!) : []
  })
  orderError.value = ''
  saving.value = true
  try {
    await api('PUT', '/v1/accounts/order', { type, ids })
    reloadCatalog()
  } catch (err) {
    orderError.value = err instanceof Error ? err.message : '排序儲存失敗'
    await list.reload()
  } finally {
    saving.value = false
  }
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
    <p v-if="orderError" class="st-err" role="alert">{{ orderError }}</p>
    <div v-show="items.length > 0 && list.data.value && !list.error.value" :key="renderKey" class="groups">
      <section v-for="g in groups" :key="g.type" class="group">
        <h3 class="group-title" data-testid="account-group-title">{{ g.title }}</h3>
        <ul :ref="(el) => setListEl(g.type, el)" class="st-list">
          <li v-for="a in g.rows" :key="a.id" class="st-row" data-testid="account-row">
            <span class="drag-handle" role="img" :aria-label="`拖曳排序 ${a.name}`"><Icon name="drag" /></span>
            <div class="st-main">
              <span class="name">{{ a.name }}</span>
              <span class="st-sub">
                {{ a.currency }}<template v-if="a.basket_mode">　{{ BASKETS[a.basket_mode] }}</template>
              </span>
            </div>
            <span class="st-badge" :class="{ off: a.status !== 'active' }">{{ a.status === 'active' ? '使用中' : '已關閉' }}</span>
            <button type="button" class="st-link" data-testid="edit-account" :aria-label="`編輯 ${a.name}`" @click="openEdit(a)">編輯</button>
          </li>
        </ul>
      </section>
    </div>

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

<style scoped>
.groups { display: flex; flex-direction: column; gap: 16px; }
.group { display: flex; flex-direction: column; gap: 8px; }
.group-title { margin: 0; font-size: var(--fs-sm); font-weight: 600; color: var(--text-muted); }
.drag-handle {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  align-self: stretch;
  margin: -8px 0 -8px -8px;
  color: var(--text-muted);
  cursor: grab;
  touch-action: none;
}
.sortable-ghost { opacity: 0.4; }
</style>
