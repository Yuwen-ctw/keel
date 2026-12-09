<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/notice'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import { editableLines, hasFixedLines, type Finance } from '../../lib/financeLines'
import Button from '../../components/Button.vue'
import FormField from '../../components/FormField.vue'
import Sheet from '../../components/Sheet.vue'
import ItemRow from '../../components/ItemRow.vue'
import { catalogList, useCatalog, type Account } from '../../lib/catalog'
import { catalogCtx } from '../../lib/items/ctx'
import { cardItems } from '../../lib/items/events'
import FinanceLineEditor from '../../components/FinanceLineEditor.vue'

interface Template {
  id: string
  name: string
  event_kind: string
  payload: Record<string, unknown>
  every_months: number
  day_of_month: number
  next_on: string
  status: string
  problem?: { field: string; message: string } | null
}

const list = useResource(async () => (await api<{ items: Template[] }>('GET', '/v1/recurring')).items)
const items = computed(() => list.data.value ?? [])
const actionError = ref('')

const cycleText = (t: Template) =>
  t.every_months === 1 ? `每月 ${t.day_of_month} 號` : `每 ${t.every_months} 個月 ${t.day_of_month} 號`
const statusText = (t: Template) => (t.status === 'active' ? '啟用中' : '已暫停')

// PUT 是整份取代，所以每次都帶完整範本
function fullBody(t: Template, over: Partial<Template>) {
  const m = { ...t, ...over }
  return {
    name: m.name,
    event_kind: m.event_kind,
    payload: m.payload,
    every_months: m.every_months,
    day_of_month: m.day_of_month,
    next_on: m.next_on,
    status: m.status,
  }
}

// 詳細 Sheet：同一個 Sheet 依模式切換檢視、修改內容、修改設定
type Mode = 'view' | 'content' | 'settings'
const showDetail = ref(false)
const selectedId = ref('')
const mode = ref<Mode>('view')
const selected = computed(() => items.value.find((t) => t.id === selectedId.value) ?? null)
const finance = computed(() => (selected.value?.payload.finance ?? {}) as Finance)
// payload 沒有可編輯明細，或含餘額／修改提案時，不提供修改內容
const canEditContent = computed(() => editableLines(finance.value).length > 0 && !hasFixedLines(finance.value))

// 範本的明細以卡片的項目列呈現。範本模式：視為草稿；扣款餘額沒有新餘額，只顯示增減；不提供「修改這一項」
const catalog = useCatalog()
const templateItems = computed(() => {
  const t = selected.value
  if (!t) return []
  const f = finance.value
  const balances = f.balances?.map((b) => (b.delta != null ? { ...b, amount: '' } : b))
  const ctx = catalogCtx(
    {
      expenseCats: catalogList(catalog.expense),
      incomeCats: catalogList(catalog.income),
      budgetCats: catalogList(catalog.budget),
      tagCats: catalogList(catalog.tag),
      accounts: catalogList<Account>(catalog.accounts),
    },
    { status: 'draft' },
  )
  const payload = { ...t.payload, finance: balances ? { ...f, balances } : f }
  return cardItems({ id: t.id, kind: t.event_kind, status: 'draft', occurred_on: '', note: '', payload }, ctx)
})
const expandedLines = ref<Record<string, boolean>>({})
const detailTitle = computed(() => {
  if (mode.value === 'content') return '修改內容'
  if (mode.value === 'settings') return '修改設定'
  return selected.value?.name ?? ''
})

function openDetail(t: Template) {
  selectedId.value = t.id
  expandedLines.value = {}
  mode.value = 'view'
  actionError.value = ''
  showDetail.value = true
}

// 暫停／恢復：請求期間停用所有操作，避免同時送出
const toggling = ref(false)
async function toggle(t: Template) {
  if (toggling.value) return
  toggling.value = true
  actionError.value = ''
  try {
    await api('PUT', `/v1/recurring/${t.id}`, fullBody(t, { status: t.status === 'active' ? 'paused' : 'active' }))
    await list.reload()
  } catch (e) {
    actionError.value = errorMessage(e)
  } finally {
    toggling.value = false
  }
}

// 修改內容：後端錯誤交給編輯表單，由它對應到欄位
const saving = ref(false)
const contentError = ref<ApiError | null>(null)
function openContent() {
  contentError.value = null
  mode.value = 'content'
}
async function submitContent(v: { finance: Finance }) {
  const t = selected.value
  if (!t) return
  saving.value = true
  contentError.value = null
  try {
    await api('PUT', `/v1/recurring/${t.id}`, fullBody(t, { payload: { ...t.payload, finance: v.finance } }))
    await list.reload()
    mode.value = 'view'
  } catch (e) {
    contentError.value = e instanceof ApiError ? e : new ApiError(0, 'unknown', errorMessage(e))
  } finally {
    saving.value = false
  }
}

// 修改設定
const f = reactive({ name: '', every: 1, day: 1, next: '' })
const settingsForm = useFormErrors(['name', 'every_months', 'day_of_month', 'next_on'])
function openSettings() {
  const t = selected.value
  if (!t) return
  Object.assign(f, { name: t.name, every: t.every_months, day: t.day_of_month, next: t.next_on })
  settingsForm.clear()
  mode.value = 'settings'
}
async function submitSettings() {
  const t = selected.value
  if (!t) return
  const over = { name: f.name, every_months: Number(f.every), day_of_month: Number(f.day), next_on: f.next }
  const ok = await settingsForm.run(() => api('PUT', `/v1/recurring/${t.id}`, fullBody(t, over)))
  if (ok) {
    await list.reload()
    mode.value = 'view'
  }
}

// 刪除
const showDelete = ref(false)
const deleting = ref(false)
const deleteError = ref('')
function openDelete() {
  deleteError.value = ''
  showDelete.value = true
}
async function confirmDelete() {
  const t = selected.value
  if (!t) return
  deleting.value = true
  deleteError.value = ''
  try {
    await api('DELETE', `/v1/recurring/${t.id}`)
    showDelete.value = false
    showDetail.value = false
    await list.reload()
  } catch (e) {
    if (e instanceof ApiError && e.code === 'not_found') {
      // 已在別處刪除：關閉 Sheet 並重新載入列表
      showDelete.value = false
      showDetail.value = false
      await list.reload()
    } else deleteError.value = errorMessage(e)
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <div class="st-page">
    <p v-if="list.error.value" class="st-err" role="alert">
      {{ list.error.value.message }}
      <button type="button" class="st-link" @click="list.reload()">重試</button>
    </p>
    <p v-else-if="!list.data.value" class="st-muted">載入中…</p>
    <p v-else-if="items.length === 0" class="st-muted">在草稿卡片上按「存成範本」建立</p>
    <ul v-else class="st-list">
      <li v-for="t in items" :key="t.id" class="st-row">
        <button type="button" class="st-main rowbtn" data-testid="template-row" @click="openDetail(t)">
          <span>{{ t.name }}</span>
          <span class="st-sub">{{ cycleText(t) }}　下次 {{ t.next_on }}</span>
          <span v-if="t.problem" class="st-sub rs-problem" data-testid="template-problem">{{ t.problem.message }}</span>
        </button>
        <span class="st-badge" :class="{ off: t.status !== 'active' }">{{ statusText(t) }}</span>
      </li>
    </ul>

    <Sheet v-model="showDetail" :title="detailTitle">
      <template v-if="selected">
        <template v-if="mode === 'view'">
          <p v-if="actionError" class="st-err" role="alert">{{ actionError }}</p>
          <p class="st-sub">{{ cycleText(selected) }}　下次 {{ selected.next_on }}　{{ statusText(selected) }}</p>
          <ul class="rs-lines">
            <ItemRow
              v-for="item in templateItems"
              :key="item.key"
              :item="item"
              :expanded="!!expandedLines[item.key]"
              :can-edit="false"
              @toggle="expandedLines = { ...expandedLines, [item.key]: !expandedLines[item.key] }"
            />
          </ul>
          <div class="st-actions">
            <Button v-if="canEditContent" variant="secondary" :disabled="toggling" @click="openContent">修改內容</Button>
            <Button variant="secondary" :disabled="toggling" @click="openSettings">修改設定</Button>
            <Button variant="secondary" :disabled="toggling" @click="toggle(selected)">{{ toggling ? '處理中…' : selected.status === 'active' ? '暫停' : '恢復' }}</Button>
            <Button variant="danger" :disabled="toggling" @click="openDelete">刪除</Button>
          </div>
        </template>
        <FinanceLineEditor
          v-else-if="mode === 'content'"
          :finance="finance"
          :occurred-on="null"
          deduction
          :saving="saving"
          :error="contentError"
          @submit="submitContent"
          @cancel="mode = 'view'"
        />
        <form v-else class="st-form" novalidate @submit.prevent="submitSettings">
          <p v-if="settingsForm.general.value" class="st-err" role="alert">{{ settingsForm.general.value }}</p>
          <FormField label="名稱" :error="settingsForm.errors.name"><input v-model="f.name" type="text" maxlength="50" /></FormField>
          <FormField label="每幾個月" :error="settingsForm.errors.every_months"><input v-model.number="f.every" type="number" min="1" max="12" inputmode="numeric" /></FormField>
          <FormField label="每月幾號" :error="settingsForm.errors.day_of_month"><input v-model.number="f.day" type="number" min="1" max="31" inputmode="numeric" /></FormField>
          <FormField label="下次日期" :error="settingsForm.errors.next_on"><input v-model="f.next" type="date" /></FormField>
          <Button type="submit" variant="primary" block :disabled="settingsForm.busy.value">儲存</Button>
          <Button variant="secondary" block @click="mode = 'view'">取消</Button>
        </form>
      </template>
    </Sheet>

    <Sheet v-model="showDelete" title="刪除這個範本？">
      <p v-if="deleteError" class="st-err" role="alert">{{ deleteError }}</p>
      <p>已產生的草稿不受影響。</p>
      <div class="st-actions">
        <Button variant="danger" :disabled="deleting" @click="confirmDelete">確認刪除</Button>
        <Button variant="secondary" @click="showDelete = false">取消</Button>
      </div>
    </Sheet>
  </div>
</template>

<style scoped>
.rs-lines {
  list-style: none;
  margin: 0;
  padding: 0;
}
.rs-problem {
  color: var(--danger);
}
.rowbtn {
  border: 0;
  background: transparent;
  padding: 0;
  text-align: left;
  color: inherit;
  font: inherit;
  min-height: var(--tap);
  justify-content: center;
}
</style>
