<script setup lang="ts">
import { ref, watch } from 'vue'
import { foodUsage, reapplyFood } from '../lib/diet'
import { showError } from '../lib/notice'
import Button from './Button.vue'
import DraftCard from './DraftCard.vue'
import Sheet from './Sheet.vue'

// 食物修改後詢問是否把新的營養數值套用到過去的紀錄。
// foodIds 換成新的清單時，依序查詢每個食物的使用筆數；有使用的逐一詢問，選「更新」時建立修改提案草稿並顯示。
// 全部處理完（含沒有任何使用的情況）時 emit done。
const props = defineProps<{ foodIds: string[] }>()
const emit = defineEmits<{ done: [] }>()

const open = ref(false)
const usage = ref(0)
const applying = ref(false)
const draftId = ref<string | null>(null)
let queue: string[] = []
let current: string | null = null

async function next() {
  while (queue.length > 0) {
    const id = queue.shift()!
    let n = 0
    try {
      n = await foodUsage(id)
    } catch {
      n = 0
    }
    if (n > 0) {
      current = id
      usage.value = n
      draftId.value = null
      open.value = true
      return
    }
  }
  current = null
  emit('done')
}

watch(
  () => props.foodIds,
  (ids) => {
    if (ids.length === 0) return
    queue = [...ids]
    void next()
  },
  { immediate: true },
)

watch(open, (v) => {
  if (!v && current) {
    current = null
    void next()
  }
})

async function reapply() {
  const id = current
  if (!id || applying.value) return
  applying.value = true
  try {
    draftId.value = (await reapplyFood(id)).id
  } catch (e) {
    showError(e)
    open.value = false
  } finally {
    applying.value = false
  }
}
</script>

<template>
  <Sheet v-model="open" title="更新過去的紀錄">
    <DraftCard v-if="draftId" :event-id="draftId" />
    <template v-else>
      <p class="rp-ask">共有 {{ usage }} 筆紀錄使用此食物，是否以新的營養數值更新？</p>
      <div class="rp-actions">
        <Button type="button" variant="secondary" @click="open = false">不更新</Button>
        <Button type="button" variant="primary" :disabled="applying" @click="reapply">更新</Button>
      </div>
    </template>
  </Sheet>
</template>

<style scoped>
.rp-ask {
  margin: 0 0 16px;
  line-height: 1.6;
}
.rp-actions {
  display: flex;
  gap: 8px;
}
.rp-actions > * {
  flex: 1;
}
</style>
