<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../../lib/api'
import { todayTaipei } from '../../lib/dates'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import Button from '../../components/Button.vue'
import FormField from '../../components/FormField.vue'
import Sheet from '../../components/Sheet.vue'

interface Template {
  id: string
  name: string
  event_kind: string
  payload: Record<string, unknown>
  every_months: number
  day_of_month: number
  next_on: string
  status: string
}
interface EventItem {
  id: string
  kind: string
  occurred_on: string
  note: string
}

const KINDS: Record<string, string> = { general: '一般', salary: '薪資' }

const list = useResource(async () => (await api<{ items: Template[] }>('GET', '/v1/recurring')).items)
const items = computed(() => list.data.value ?? [])
const actionError = ref('')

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
async function toggle(t: Template) {
  actionError.value = ''
  try {
    await api('PUT', `/v1/recurring/${t.id}`, fullBody(t, { status: t.status === 'active' ? 'paused' : 'active' }))
    await list.reload()
  } catch (e) {
    actionError.value = e instanceof Error ? e.message : '發生錯誤，請稍後再試'
  }
}

// 調整下次日期
const showNext = ref(false)
const nextTpl = ref<Template | null>(null)
const nextOn = ref('')
const nextForm = useFormErrors(['next_on'])
function openNext(t: Template) {
  nextTpl.value = t
  nextOn.value = t.next_on
  nextForm.clear()
  showNext.value = true
}
async function submitNext() {
  const t = nextTpl.value
  if (!t) return
  const ok = await nextForm.run(() => api('PUT', `/v1/recurring/${t.id}`, fullBody(t, { next_on: nextOn.value })))
  if (ok) {
    showNext.value = false
    await list.reload()
  }
}

// 新增：先從已入帳事件複製內容
const showAdd = ref(false)
const events = ref<EventItem[]>([])
const eventsLoading = ref(false)
const eventsError = ref('')
const sourceId = ref('')
const payload = ref<Record<string, unknown> | null>(null)
const f = reactive({ name: '', kind: 'general', every: 1, day: 1, next: '' })
const addForm = useFormErrors(['name', 'event_kind', 'payload', 'every_months', 'day_of_month', 'next_on', 'source'])
const eventLabel = (e: EventItem) => `${e.occurred_on}　${e.note || KINDS[e.kind] || e.kind}`

async function loadEvents() {
  eventsLoading.value = true
  eventsError.value = ''
  try {
    const res = await api<{ items: EventItem[] }>('GET', '/v1/events?status=confirmed&limit=20')
    events.value = res.items.filter((e) => e.kind in KINDS)
  } catch (e) {
    eventsError.value = e instanceof Error ? e.message : '發生錯誤，請稍後再試'
  } finally {
    eventsLoading.value = false
  }
}
function openAdd() {
  Object.assign(f, { name: '', kind: 'general', every: 1, day: 1, next: todayTaipei() })
  sourceId.value = ''
  payload.value = null
  addForm.clear()
  showAdd.value = true
  void loadEvents()
}
async function pickSource() {
  payload.value = null
  const id = sourceId.value
  if (!id) return
  addForm.clear()
  try {
    const ev = await api<EventItem & { payload?: Record<string, unknown> }>('GET', `/v1/events/${id}`)
    if (sourceId.value !== id) return
    payload.value = ev.payload ?? {}
    if (!f.name) f.name = ev.note || ''
    if (ev.kind in KINDS) f.kind = ev.kind
    const d = Number(ev.occurred_on.slice(8, 10))
    if (d >= 1 && d <= 31) f.day = d
  } catch (e) {
    addForm.errors.source = e instanceof Error ? e.message : '發生錯誤，請稍後再試'
  }
}
watch(sourceId, () => void pickSource())
async function submitAdd() {
  addForm.clear()
  if (!payload.value) {
    addForm.errors.source = '請先選擇要複製的已入帳事件'
    return
  }
  const body = {
    name: f.name,
    event_kind: f.kind,
    payload: payload.value,
    every_months: Number(f.every),
    day_of_month: Number(f.day),
    next_on: f.next,
  }
  const ok = await addForm.run(() => api('POST', '/v1/recurring', body))
  if (ok) {
    showAdd.value = false
    await list.reload()
  }
}
</script>

<template>
  <div class="st-page">
    <div class="st-bar">
      <p class="st-muted">定期產生草稿的範本，例如房租、訂閱、薪資。</p>
      <Button data-testid="add-template" @click="openAdd">新增範本</Button>
    </div>

    <p v-if="actionError" class="st-err" role="alert">{{ actionError }}</p>
    <p v-if="list.error.value" class="st-err" role="alert">
      {{ list.error.value.message }}
      <button type="button" class="st-link" @click="list.reload()">重試</button>
    </p>
    <p v-else-if="!list.data.value" class="st-muted">載入中…</p>
    <p v-else-if="items.length === 0" class="st-muted">還沒有週期性範本</p>
    <ul v-else class="st-list">
      <li v-for="t in items" :key="t.id" class="st-row" data-testid="template-row">
        <div class="st-main">
          <span>{{ t.name }}</span>
          <span class="st-sub">每 {{ t.every_months }} 個月，{{ t.day_of_month }} 號　下次 {{ t.next_on }}</span>
        </div>
        <span class="st-badge" :class="{ off: t.status !== 'active' }">{{ t.status === 'active' ? '啟用中' : '已暫停' }}</span>
        <button type="button" class="st-link" data-testid="edit-next" :aria-label="`調整 ${t.name} 的下次日期`" @click="openNext(t)">調整日期</button>
        <button type="button" class="st-link" data-testid="toggle-status" :aria-label="`${t.status === 'active' ? '暫停' : '恢復'} ${t.name}`" @click="toggle(t)">
          {{ t.status === 'active' ? '暫停' : '恢復' }}
        </button>
      </li>
    </ul>

    <Sheet v-model="showNext" title="調整下次日期">
      <form class="st-form" novalidate @submit.prevent="submitNext">
        <p v-if="nextForm.general.value" class="st-err" role="alert">{{ nextForm.general.value }}</p>
        <FormField label="下次日期" :error="nextForm.errors.next_on"><input v-model="nextOn" type="date" /></FormField>
        <Button type="submit" variant="primary" block :disabled="nextForm.busy.value">儲存</Button>
      </form>
    </Sheet>

    <Sheet v-model="showAdd" title="新增週期性範本">
      <form class="st-form" novalidate @submit.prevent="submitAdd">
        <p v-if="addForm.general.value" class="st-err" role="alert">{{ addForm.general.value }}</p>
        <FormField label="從已入帳事件複製" :error="addForm.errors.source">
          <select v-model="sourceId" :disabled="eventsLoading">
            <option value="">{{ eventsLoading ? '載入中…' : '請選擇事件' }}</option>
            <option v-for="e in events" :key="e.id" :value="e.id">{{ eventLabel(e) }}</option>
          </select>
        </FormField>
        <p v-if="eventsError" class="st-err" role="alert">
          {{ eventsError }}
          <button type="button" class="st-link" @click="loadEvents">重試</button>
        </p>
        <p v-else-if="!eventsLoading && events.length === 0" class="st-muted">還沒有可複製的已入帳事件</p>
        <FormField label="名稱" :error="addForm.errors.name"><input v-model="f.name" type="text" maxlength="50" /></FormField>
        <FormField label="事件類型" :error="addForm.errors.event_kind">
          <select v-model="f.kind">
            <option v-for="(label, k) in KINDS" :key="k" :value="k">{{ label }}</option>
          </select>
        </FormField>
        <FormField label="每幾個月" :error="addForm.errors.every_months"><input v-model.number="f.every" type="number" min="1" max="12" inputmode="numeric" /></FormField>
        <FormField label="每月幾號" :error="addForm.errors.day_of_month"><input v-model.number="f.day" type="number" min="1" max="31" inputmode="numeric" /></FormField>
        <FormField label="下次日期" :error="addForm.errors.next_on"><input v-model="f.next" type="date" /></FormField>
        <Button type="submit" variant="primary" block :disabled="addForm.busy.value">建立</Button>
      </form>
    </Sheet>
  </div>
</template>
