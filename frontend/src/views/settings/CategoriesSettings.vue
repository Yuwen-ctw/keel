<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import Sortable from 'sortablejs'
import { api } from '../../lib/api'
import { moveId } from '../../lib/reorder'
import Icon from '../../components/Icon.vue'
import { reloadCatalog } from '../../lib/catalog'
import { NATURES } from '../../lib/categoryLabels'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import Button from '../../components/Button.vue'
import FormField from '../../components/FormField.vue'
import Sheet from '../../components/Sheet.vue'

interface Cat {
  id: string
  kind: string
  name: string
  parent_id: string | null
  status: string
  merged_into: string | null
  nature: string | null
  currency?: string | null
}

const KINDS = [
  { key: 'expense', label: '消費類型' },
  { key: 'budget', label: '預算' },
  { key: 'income', label: '收入類型' },
  { key: 'tag', label: '標籤' },
]

const kind = ref('expense')
const list = useResource(async () => (await api<{ items: Cat[] }>('GET', `/v1/categories?kind=${kind.value}`)).items)
watch(kind, () => void list.reload())

const all = computed(() => list.data.value ?? [])
const nameOf = (id: string | null) => all.value.find((c) => c.id === id)?.name ?? '其他分類'

// 兩層樹狀：頂層依序，子類在上層底下；上層不在列表中的子類當作頂層
const tree = computed(() => {
  const ids = new Set(all.value.map((c) => c.id))
  return all.value
    .filter((c) => !c.parent_id || !ids.has(c.parent_id))
    .map((t) => ({ c: t, kids: all.value.filter((c) => c.parent_id === t.id) }))
})

// 拖拉排序：頂層一個清單、每個上層的子類各一個清單，group 名稱不同所以不能跨清單移動
const topEl = ref<HTMLElement | null>(null)
const subEls = new Map<string, HTMLElement>()
function setSubEl(id: string, el: unknown) {
  if (el instanceof HTMLElement) subEls.set(id, el)
  else subEls.delete(id)
}
let sortables: Sortable[] = []
const saving = ref(false)
const orderError = ref('')
// 儲存中或列表載入中（例如剛切換種類，畫面還是舊種類的列表）不能拖拉
const locked = computed(() => saving.value || list.loading.value)
watch(locked, (v) => {
  for (const s of sortables) s.option('disabled', v)
})
// 拖拉進行中資料被換掉時（例如新增分類後重新載入），延到放開後才重建，並放棄這次拖拉
let dragging = false
let stale = false
// 變更時 Vue 重新建立整個列表（拖拉中資料被換掉後用）
const renderKey = ref(0)

function rebuildSortables() {
  for (const s of sortables) s.destroy()
  sortables = []
  const make = (el: HTMLElement, group: string, parent: string | null) =>
    sortables.push(
      Sortable.create(el, {
        handle: '.drag-handle',
        group,
        animation: 150,
        disabled: locked.value,
        onStart: () => (dragging = true),
        onEnd: (e) => void onDrop(e, parent),
      }),
    )
  if (topEl.value) make(topEl.value, 'cat-top', null)
  for (const [id, el] of subEls) if (el.isConnected) make(el, `cat-${id}`, id)
}
watch(
  tree,
  () =>
    void nextTick(() => {
      if (dragging) stale = true
      else rebuildSortables()
    }),
  { flush: 'post' },
)
watch(kind, () => (orderError.value = ''))
onMounted(rebuildSortables)
onBeforeUnmount(() => {
  for (const s of sortables) s.destroy()
  sortables = []
})

async function onDrop(e: Sortable.SortableEvent, parent: string | null) {
  dragging = false
  // 拖拉中資料已被換掉：DOM 與新資料的對應無法還原，整個列表重新建立，這次拖拉不存檔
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
  const level = parent === null ? tree.value.map((t) => t.c) : (tree.value.find((t) => t.c.id === parent)?.kids ?? [])
  const ids = moveId(level.map((c) => c.id), oldIndex, newIndex)
  const moved = new Set(ids)
  const byId = new Map(all.value.map((c) => [c.id, c]))
  list.data.value = [...all.value.filter((c) => !moved.has(c.id)), ...ids.map((id) => byId.get(id)!)]
  orderError.value = ''
  saving.value = true
  try {
    await api('PUT', '/v1/categories/order', { kind: kind.value, parent_id: parent, ids })
    reloadCatalog()
  } catch (err) {
    orderError.value = err instanceof Error ? err.message : '排序儲存失敗'
    await list.reload()
  } finally {
    saving.value = false
  }
}
const canParent = computed(() => kind.value !== 'tag')
const hasNature = computed(() => kind.value === 'expense')
// 只有頂層預算可選幣別；子預算沿用上層
const showCurrency = computed(() => kind.value === 'budget' && !add.parent)
const topChoices = computed(() => all.value.filter((c) => !c.parent_id && c.status === 'active' && !c.merged_into))

async function refresh() {
  await list.reload()
  reloadCatalog()
}

// 新增
const showAdd = ref(false)
const add = reactive({ name: '', parent: '', nature: '', currency: 'TWD' })
const addForm = useFormErrors(['name', 'parent_id', 'nature', 'kind', 'currency'])
function openAdd() {
  Object.assign(add, { name: '', parent: '', nature: '', currency: 'TWD' })
  addForm.clear()
  showAdd.value = true
}
async function submitAdd() {
  const body: Record<string, string> = { kind: kind.value, name: add.name }
  if (add.parent) body.parent_id = add.parent
  if (hasNature.value && add.nature) body.nature = add.nature
  if (showCurrency.value) body.currency = add.currency
  const ok = await addForm.run(() => api('POST', '/v1/categories', body))
  if (ok) {
    showAdd.value = false
    await refresh()
  }
}

// 管理
const managing = ref<Cat | null>(null)
const showManage = ref(false)
const form = reactive({ name: '', nature: '', into: '' })
const mForm = useFormErrors(['name', 'nature', 'into'])
const confirmDelete = ref(false)
function openManage(c: Cat) {
  managing.value = c
  Object.assign(form, { name: c.name, nature: c.nature ?? '', into: '' })
  mForm.clear()
  confirmDelete.value = false
  showManage.value = true
}
watch(showManage, (v) => {
  if (!v) managing.value = null
})
// 預算只能合併到同幣別的預算；其他分類沒有幣別（null），不受影響
const mergeTargets = computed(() =>
  all.value.filter(
    (c) =>
      c.id !== managing.value?.id &&
      c.status === 'active' &&
      !c.merged_into &&
      (c.currency ?? null) === (managing.value?.currency ?? null),
  ),
)
const targetLabel = (c: Cat) => (c.parent_id ? `${nameOf(c.parent_id)}／${c.name}` : c.name)

// 動作成功後重載列表；單純改名或資金性質時視窗留著並更新內容，其餘動作關閉視窗
async function act(fn: () => Promise<unknown>, close = false) {
  const ok = await mForm.run(fn)
  if (!ok) return
  await refresh()
  const id = managing.value?.id
  const fresh = all.value.find((c) => c.id === id)
  if (close || !fresh) showManage.value = false
  else managing.value = fresh
}
const patch = (body: Record<string, unknown>) => act(() => api('PATCH', `/v1/categories/${managing.value!.id}`, body))
const rename = () => patch({ name: form.name })
const saveNature = () => patch({ nature: form.nature || null })
const archive = () => act(() => api('PATCH', `/v1/categories/${managing.value!.id}`, { status: 'archived' }), true)
const merge = () => {
  mForm.clear()
  if (!form.into) {
    mForm.errors.into = '請選擇合併目標'
    return
  }
  return act(() => api('POST', `/v1/categories/${managing.value!.id}/merge`, { into: form.into }), true)
}
const unmerge = () => act(() => api('POST', `/v1/categories/${managing.value!.id}/unmerge`), true)
const unarchive = () => act(() => api('PATCH', `/v1/categories/${managing.value!.id}`, { status: 'active' }), true)
const remove = () => act(() => api('DELETE', `/v1/categories/${managing.value!.id}`), true)
</script>

<template>
  <div class="st-page">
    <div class="st-tabs" role="group" aria-label="分類種類">
      <button
        v-for="k in KINDS"
        :key="k.key"
        type="button"
        class="st-tab"
        :aria-pressed="kind === k.key"
        @click="kind = k.key"
      >{{ k.label }}</button>
    </div>
    <div class="st-bar">
      <p class="st-muted">最多兩層；合併後原分類的歷史會併入目標。</p>
      <Button data-testid="add-category" @click="openAdd">新增分類</Button>
    </div>

    <p v-if="list.error.value" class="st-err" role="alert">
      {{ list.error.value.message }}
      <button type="button" class="st-link" @click="list.reload()">重試</button>
    </p>
    <p v-else-if="!list.data.value" class="st-muted">載入中…</p>
    <p v-else-if="tree.length === 0" class="st-muted">還沒有分類</p>
    <p v-if="orderError" class="st-err" role="alert">{{ orderError }}</p>
    <ul v-show="tree.length > 0 && list.data.value && !list.error.value" :key="renderKey" ref="topEl" class="st-list">
      <li v-for="t in tree" :key="t.c.id" class="group">
        <div class="st-row" data-testid="cat-row">
          <span class="drag-handle" role="img" :aria-label="`拖曳排序 ${t.c.name}`"><Icon name="drag" /></span>
          <div class="st-main">
            <span class="name">{{ t.c.name }}</span>
            <span v-if="t.c.currency === 'USD'" class="st-badge cur-badge">USD</span>
            <span v-if="t.c.nature" class="st-sub">{{ NATURES[t.c.nature] ?? t.c.nature }}</span>
          </div>
          <span v-if="t.c.merged_into" class="st-badge off">已併入 {{ nameOf(t.c.merged_into) }}</span>
          <span v-else-if="t.c.status !== 'active'" class="st-badge off">已封存</span>
          <button type="button" class="st-link" data-testid="manage" :aria-label="`管理 ${t.c.name}`" @click="openManage(t.c)">管理</button>
        </div>
        <ul v-if="t.kids.length" :ref="(el) => setSubEl(t.c.id, el)" class="st-list sub">
          <li v-for="k in t.kids" :key="k.id" class="st-row child" data-testid="cat-row">
            <span class="drag-handle" role="img" :aria-label="`拖曳排序 ${k.name}`"><Icon name="drag" /></span>
            <div class="st-main">
              <span class="name">{{ k.name }}</span>
              <span v-if="k.currency === 'USD'" class="st-badge cur-badge">USD</span>
              <span v-if="k.nature" class="st-sub">{{ NATURES[k.nature] ?? k.nature }}</span>
            </div>
            <span v-if="k.merged_into" class="st-badge off">已併入 {{ nameOf(k.merged_into) }}</span>
            <span v-else-if="k.status !== 'active'" class="st-badge off">已封存</span>
            <button type="button" class="st-link" data-testid="manage" :aria-label="`管理 ${k.name}`" @click="openManage(k)">管理</button>
          </li>
        </ul>
      </li>
    </ul>

    <Sheet v-model="showAdd" title="新增分類">
      <form class="st-form" novalidate @submit.prevent="submitAdd">
        <p v-if="addForm.general.value" class="st-err" role="alert">{{ addForm.general.value }}</p>
        <FormField label="名稱" :error="addForm.errors.name"><input v-model="add.name" type="text" maxlength="50" /></FormField>
        <FormField v-if="canParent" label="上層分類" :error="addForm.errors.parent_id">
          <select v-model="add.parent">
            <option value="">無（頂層）</option>
            <option v-for="t in topChoices" :key="t.id" :value="t.id">{{ t.name }}</option>
          </select>
        </FormField>
        <FormField v-if="showCurrency" label="幣別" :error="addForm.errors.currency">
          <select v-model="add.currency">
            <option value="TWD">TWD</option>
            <option value="USD">USD</option>
          </select>
        </FormField>
        <FormField v-if="hasNature" label="資金性質" :error="addForm.errors.nature">
          <select v-model="add.nature">
            <option value="">未設定</option>
            <option v-for="(label, k) in NATURES" :key="k" :value="k">{{ label }}</option>
          </select>
        </FormField>
        <Button type="submit" variant="primary" block :disabled="addForm.busy.value">建立</Button>
      </form>
    </Sheet>

    <Sheet v-model="showManage" :title="managing ? `管理分類：${managing.name}` : '管理分類'">
      <div v-if="managing" class="st-form">
        <p v-if="mForm.general.value" class="st-err" role="alert">{{ mForm.general.value }}</p>
        <p v-if="managing.merged_into" class="st-muted">已併入 {{ nameOf(managing.merged_into) }}</p>
        <p v-else-if="managing.status !== 'active'" class="st-muted">已封存</p>

        <form class="st-section" novalidate @submit.prevent="rename">
          <FormField label="名稱" :error="mForm.errors.name"><input v-model="form.name" type="text" maxlength="50" /></FormField>
          <Button type="submit" variant="secondary" :disabled="mForm.busy.value">儲存名稱</Button>
        </form>

        <form v-if="hasNature" class="st-section" novalidate @submit.prevent="saveNature">
          <FormField label="資金性質" :error="mForm.errors.nature">
            <select v-model="form.nature">
              <option value="">未設定</option>
              <option v-for="(label, k) in NATURES" :key="k" :value="k">{{ label }}</option>
            </select>
          </FormField>
          <Button type="submit" variant="secondary" :disabled="mForm.busy.value">儲存資金性質</Button>
        </form>

        <div v-if="managing.merged_into" class="st-section">
          <Button variant="secondary" :disabled="mForm.busy.value" @click="unmerge">取消合併</Button>
        </div>
        <form v-else-if="managing.status === 'active'" class="st-section" novalidate @submit.prevent="merge">
          <FormField label="合併到" :error="mForm.errors.into">
            <select v-model="form.into">
              <option value="">請選擇目標分類</option>
              <option v-for="c in mergeTargets" :key="c.id" :value="c.id">{{ targetLabel(c) }}</option>
            </select>
          </FormField>
          <Button type="submit" variant="secondary" :disabled="mForm.busy.value">合併</Button>
        </form>

        <Button v-if="managing.status === 'active' && !managing.merged_into" variant="danger" :disabled="mForm.busy.value" @click="archive">封存</Button>
        <Button v-else-if="!managing.merged_into" variant="secondary" :disabled="mForm.busy.value" @click="unarchive">解除封存</Button>

        <div v-if="confirmDelete" class="st-section">
          <p>確定要刪除「{{ managing.name }}」？</p>
          <Button variant="secondary" :disabled="mForm.busy.value" @click="confirmDelete = false">取消</Button>
          <Button variant="danger" :disabled="mForm.busy.value" @click="remove">確認刪除</Button>
        </div>
        <Button v-else variant="danger" :disabled="mForm.busy.value" @click="confirmDelete = true">刪除</Button>
      </div>
    </Sheet>
  </div>
</template>

<style scoped>
.group { display: flex; flex-direction: column; gap: 8px; }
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
