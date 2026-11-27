<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { foodUsage, reapplyFood } from '../lib/diet'
import { showError } from '../lib/notice'
import { finishCurrent, reapplyState, resetReapplyQueue, takeNext } from '../lib/reapplyQueue'
import Button from './Button.vue'
import DraftCard from './DraftCard.vue'
import Sheet from './Sheet.vue'

// 食物修改後詢問是否把新的營養數值套用到過去的紀錄（全域佇列，在 AppShell 掛載一次）。
// 依序查詢每個食物的使用筆數；有使用的逐一詢問，選「更新」時建立修改提案草稿並顯示；
// 沒有使用或查詢失敗的直接略過。關閉視窗即處理完目前的食物。
const open = ref(false)
const usage = ref(0)
const applying = ref(false)
const draftId = ref<string | null>(null)

async function ask(id: string) {
  let n = 0
  try {
    n = await foodUsage(id)
  } catch {
    n = 0
  }
  if (reapplyState.current !== id) return
  if (n === 0) {
    finishCurrent()
    return
  }
  usage.value = n
  draftId.value = null
  open.value = true
}

watch(
  () => [reapplyState.current, reapplyState.queue.length] as const,
  ([current, pending]) => {
    if (current !== null || pending === 0) return
    const id = takeNext()
    if (id) void ask(id)
  },
  { immediate: true },
)

watch(open, (v) => {
  if (!v && reapplyState.current) finishCurrent()
})

// 卸載（例如登入失效導向登入頁）時清空佇列：否則目前的食品停在詢問中，之後的請求永遠不會被處理。
onBeforeUnmount(() => {
  open.value = false
  resetReapplyQueue()
})

async function reapply() {
  const id = reapplyState.current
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
