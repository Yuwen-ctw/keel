<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { listBackTo } from '../../lib/listBack'
import { NUTRIENTS, archiveFood, deleteFood, unarchiveFood, getFood, saveFood, type FoodInput, type NutrientKey } from '../../lib/diet'
import { useFormErrors } from '../../lib/formErrors'
import { useResource } from '../../lib/useResource'
import Button from '../../components/Button.vue'
import FoodForm from '../../components/FoodForm.vue'
import { requestReapply } from '../../lib/reapplyQueue'
import Sheet from '../../components/Sheet.vue'
import { sourceText } from '../../lib/foodLabels'

const props = defineProps<{ id?: string }>()
const router = useRouter()
// 回到食品列表；從列表進來時保留原本的關鍵字與標籤
const back = () => router.push(listBackTo('/settings/foods'))

const blank = (): FoodInput => ({
  kind: 'food',
  name: '',
  brand: '',
  base_amount: '100',
  base_unit: 'g',
  nutrients: Object.fromEntries(NUTRIENTS.map((n) => [n.key, '0'])) as Record<NutrientKey, string>,
  source: 'user',
  source_urls: [],
  looked_up_at: null,
  units: [],
})

const loaded = useResource(async () => (props.id ? await getFood(props.id) : null))
const ready = computed(() => !props.id || !!loaded.data.value)

const initial = computed((): FoodInput => {
  const f = loaded.data.value
  if (!f) return blank()
  return {
    kind: f.kind,
    name: f.name,
    brand: f.brand,
    base_amount: f.base_amount,
    base_unit: f.base_unit,
    nutrients: { ...f.nutrients },
    source: f.source,
    source_urls: f.source_urls,
    looked_up_at: f.looked_up_at,
    units: f.units.map((u) => ({ ...u })),
    ingredients: f.ingredients.map((i) => ({ food_id: i.food_id, quantity: i.quantity, unit: i.unit })),
  }
})
// 參考網址只渲染 http、https（其他協定如 javascript: 不顯示）
const sourceLinks = computed(() => (initial.value.source_urls ?? []).filter(isWebURL))
function isWebURL(u: string): boolean {
  try {
    const p = new URL(u).protocol
    return p === 'http:' || p === 'https:'
  } catch {
    return false
  }
}
// 參考網址只顯示主機名稱；無法解析時顯示完整網址
function hostOf(u: string): string {
  try {
    return new URL(u).hostname
  } catch {
    return u
  }
}
// 讀不到的食材以讀取食品時附上的名稱顯示
const nameOf = (foodId: string) => loaded.data.value?.ingredients.find((i) => i.food_id === foodId)?.name ?? ''
const exclude = computed(() => (props.id ? [props.id] : []))
const foodName = computed(() => loaded.data.value?.name ?? '')

const fe = useFormErrors([
  'kind',
  'name',
  'brand',
  'base_amount',
  'base_unit',
  'units',
  'ingredients',
  ...NUTRIENTS.map((n) => `nutrients.${n.key}`),
])

async function submit(input: FoodInput) {
  const ok = await fe.run(() => saveFood(props.id ?? null, input))
  if (!ok) return
  // 修改既有食品：有紀錄使用時詢問是否套用到過去紀錄，處理完才返回
  if (props.id) await requestReapply([props.id])
  await back()
}

const confirmArchive = ref(false)
async function archive() {
  if (!props.id) return
  const id = props.id
  const ok = await fe.run(() => archiveFood(id))
  confirmArchive.value = false
  if (ok) await back()
}
const confirmDelete = ref(false)
// 刪除常因食物仍被使用而失敗，原因顯示在確認視窗內（表單頂端可能不在畫面上）
const deleteError = ref('')
function openDelete() {
  deleteError.value = ''
  confirmDelete.value = true
}
async function remove() {
  if (!props.id) return
  const id = props.id
  if (await fe.run(() => deleteFood(id))) {
    confirmDelete.value = false
    await back()
  } else {
    deleteError.value = fe.general.value
  }
}

const isArchived = computed(() => loaded.data.value?.status === 'archived')
async function unarchive() {
  if (!props.id) return
  const id = props.id
  if (await fe.run(() => unarchiveFood(id))) await back()
}
</script>

<template>
  <div class="st-page">
    <p v-if="loaded.error.value" class="st-err" role="alert">
      {{ loaded.error.value.message }}
      <button type="button" class="st-link" @click="loaded.reload()">重試</button>
    </p>
    <p v-else-if="!ready" class="st-muted">載入中…</p>
    <FoodForm
      v-else
      :initial="initial"
      :exclude="exclude"
      :busy="fe.busy.value"
      :errors="fe.errors"
      :general="fe.general.value"
      :name-of="nameOf"
      @submit="submit"
    >
      <template #meta>
        <p v-if="isArchived" class="st-muted" data-testid="archived-badge">已封存</p>
        <p v-if="props.id" class="st-sub" data-testid="food-source">{{ sourceText(initial) }}</p>
        <ul v-if="props.id && sourceLinks.length" class="fe-urls" data-testid="source-urls">
          <li v-for="u in sourceLinks" :key="u">
            <a :href="u" target="_blank" rel="noopener noreferrer" class="st-link" data-testid="source-url">{{ hostOf(u) }}</a>
          </li>
        </ul>
      </template>
      <template #actions>
        <Button v-if="isArchived" type="button" variant="secondary" block :disabled="fe.busy.value" @click="unarchive">解除封存</Button>
        <Button
          v-else-if="props.id"
          type="button"
          variant="secondary"
          block
          :disabled="fe.busy.value"
          data-testid="archive-open"
          @click="confirmArchive = true"
        >
          封存
        </Button>
        <Button v-if="props.id" type="button" variant="danger" block :disabled="fe.busy.value" @click="openDelete">刪除</Button>
      </template>
    </FoodForm>

    <Sheet v-model="confirmDelete" title="刪除食物">
      <p class="fe-ask">確定要刪除「{{ foodName }}」？</p>
      <p v-if="deleteError" class="st-err" role="alert" data-testid="delete-error">{{ deleteError }}</p>
      <div class="fe-ask-actions">
        <Button type="button" variant="secondary" @click="confirmDelete = false">取消</Button>
        <Button type="button" variant="danger" :disabled="fe.busy.value" @click="remove">確認刪除</Button>
      </div>
    </Sheet>

    <Sheet v-model="confirmArchive" title="封存食物">
      <p class="fe-ask">確定要封存「{{ foodName }}」？</p>
      <div class="fe-ask-actions">
        <Button type="button" variant="secondary" @click="confirmArchive = false">取消</Button>
        <Button type="button" variant="primary" :disabled="fe.busy.value" data-testid="archive-confirm" @click="archive">確認封存</Button>
      </div>
    </Sheet>
  </div>
</template>

<style scoped>
.fe-urls { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 4px; font-size: var(--fs-sm); overflow-wrap: anywhere; }
.fe-ask {
  margin: 0 0 16px;
  line-height: 1.6;
}
.fe-ask-actions {
  display: flex;
  gap: 8px;
}
.fe-ask-actions > * {
  flex: 1;
}
</style>
