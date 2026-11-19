<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/notice'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import Button from '../../components/Button.vue'
import FormField from '../../components/FormField.vue'
import Sheet from '../../components/Sheet.vue'

interface Instruction {
  id: string
  text: string
  status: string
}

const list = useResource(
  async () => (await api<{ items: Instruction[] }>('GET', '/v1/instructions?include_archived=true')).items,
)
const items = computed(() => list.data.value ?? [])
const activeCount = computed(() => items.value.filter((i) => i.status === 'active').length)
const actionError = ref('')

const show = ref(false)
const editing = ref<Instruction | null>(null)
const text = ref('')
const form = useFormErrors(['text'])
function open(i: Instruction | null) {
  editing.value = i
  text.value = i?.text ?? ''
  form.clear()
  show.value = true
}
async function submit() {
  const i = editing.value
  const ok = await form.run(() =>
    i ? api('PATCH', `/v1/instructions/${i.id}`, { text: text.value }) : api('POST', '/v1/instructions', { text: text.value }),
  )
  if (ok) {
    show.value = false
    await list.reload()
  }
}

async function setStatus(i: Instruction, status: 'active' | 'archived') {
  actionError.value = ''
  try {
    await api('PATCH', `/v1/instructions/${i.id}`, { status })
    await list.reload()
  } catch (e) {
    actionError.value = errorMessage(e)
  }
}
</script>

<template>
  <div class="st-page">
    <div class="st-bar">
      <p class="st-muted">AI 分析時會遵守的指示；啟用中 {{ activeCount }} 條，上限 50 條。</p>
      <Button data-testid="add-instruction" @click="open(null)">新增指示</Button>
    </div>

    <p v-if="actionError" class="st-err" role="alert">{{ actionError }}</p>
    <p v-if="list.error.value" class="st-err" role="alert">
      {{ list.error.value.message }}
      <button type="button" class="st-link" @click="list.reload()">重試</button>
    </p>
    <p v-else-if="!list.data.value" class="st-muted">載入中…</p>
    <p v-else-if="items.length === 0" class="st-muted">還沒有分析指示</p>
    <ul v-else class="st-list">
      <li v-for="i in items" :key="i.id" class="st-row" data-testid="instruction-row">
        <div class="st-main">
          <span>{{ i.text }}</span>
        </div>
        <span class="st-badge" :class="{ off: i.status !== 'active' }">{{ i.status === 'active' ? '啟用中' : '已封存' }}</span>
        <button type="button" class="st-link" data-testid="edit-instruction" @click="open(i)">編輯</button>
        <button
          v-if="i.status === 'active'"
          type="button"
          class="st-link danger"
          data-testid="archive-instruction"
          @click="setStatus(i, 'archived')"
        >封存</button>
        <button v-else type="button" class="st-link" @click="setStatus(i, 'active')">恢復</button>
      </li>
    </ul>

    <Sheet v-model="show" :title="editing ? '編輯指示' : '新增指示'">
      <form class="st-form" novalidate @submit.prevent="submit">
        <p v-if="form.general.value" class="st-err" role="alert">{{ form.general.value }}</p>
        <FormField label="指示內容" :error="form.errors.text"><textarea v-model="text" maxlength="500" rows="4" /></FormField>
        <Button type="submit" variant="primary" block :disabled="form.busy.value">{{ editing ? '儲存' : '建立' }}</Button>
      </form>
    </Sheet>
  </div>
</template>
